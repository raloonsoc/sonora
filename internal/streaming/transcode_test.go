package streaming

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestResolveFormatCaseInsensitive(t *testing.T) {
	for requested, wantExtension := range map[string]string{
		"opus":  "opus",
		"OPUS":  "opus",
		"Aac":   "m4a",
		" MP3 ": "mp3",
		"nope":  "opus",
		"":      "opus",
	} {
		if got := ResolveFormat(requested).Extension; got != wantExtension {
			t.Errorf("ResolveFormat(%q).Extension = %q, want %q", requested, got, wantExtension)
		}
	}
}

func TestTranscodeOutputSampleRate(t *testing.T) {
	for name, format := range transcodeFormats {
		t.Run(name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "out."+format.Extension)

			if err := Transcode(context.Background(), "testdata/hires.flac", dest, format); err != nil {
				t.Fatalf("transcoding: %v", err)
			}

			if got := probeSampleRate(t, dest); got != format.SampleRate {
				t.Errorf("output sample rate = %d, want %d", got, format.SampleRate)
			}
			if format.SampleRate != 48000 {
				t.Errorf("%s profile sample rate = %d, want 48000", name, format.SampleRate)
			}
		})
	}
}

func probeSampleRate(t *testing.T, path string) int {
	t.Helper()

	out, err := exec.Command(
		"ffprobe",
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=sample_rate",
		"-of", "csv=p=0",
		path,
	).Output()
	if err != nil {
		t.Fatalf("running ffprobe on %s: %v", path, err)
	}

	rate, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("parsing ffprobe sample rate %q: %v", out, err)
	}
	return rate
}

// Concurrent requests for the same track and format must serialize behind
// the path lock and leave one valid, playable cache entry behind.
func TestEnsureTranscodedConcurrentSamePath(t *testing.T) {
	h := &Handler{
		TranscodeCacheDir: t.TempDir(),
		TranscodeSem:      make(chan struct{}, 4),
	}
	dest := CachePath(h.TranscodeCacheDir, "track-id", formatAAC)

	const requests = 8
	var wg sync.WaitGroup
	errs := make(chan error, requests)
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- h.ensureTranscoded(context.Background(), "testdata/hires.flac", dest, formatAAC)
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Errorf("ensureTranscoded: %v", err)
		}
	}
	if !CacheExists(dest) {
		t.Fatal("no cache entry produced")
	}
	if got := probeSampleRate(t, dest); got != formatAAC.SampleRate {
		t.Errorf("cached sample rate = %d, want %d", got, formatAAC.SampleRate)
	}
}

// Requests waiting on one track's path lock must not consume transcode
// slots: otherwise a burst for a single track blocks every other track.
func TestEnsureTranscodedWaitersDoNotHoldSemaphore(t *testing.T) {
	h := &Handler{
		TranscodeCacheDir: t.TempDir(),
		TranscodeSem:      make(chan struct{}, 1),
	}
	busyPath := CachePath(h.TranscodeCacheDir, "same-track", formatAAC)
	otherPath := CachePath(h.TranscodeCacheDir, "other-track", formatAAC)

	releaseBusy := lockForPath(busyPath)

	const waiters = 2
	var wg sync.WaitGroup
	started := make(chan struct{}, waiters)
	for i := 0; i < waiters; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			started <- struct{}{}
			_ = h.ensureTranscoded(context.Background(), "testdata/hires.flac", busyPath, formatAAC)
		}()
	}
	for i := 0; i < waiters; i++ {
		<-started
	}
	time.Sleep(100 * time.Millisecond)

	if got := len(h.TranscodeSem); got != 0 {
		t.Errorf("%d same-track waiters hold a transcode slot, want 0", got)
	}

	done := make(chan error, 1)
	go func() {
		done <- h.ensureTranscoded(context.Background(), "testdata/hires.flac", otherPath, formatAAC)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("transcoding another track while the first was locked: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("another track could not get a transcode slot while same-track requests waited")
	}

	releaseBusy()
	wg.Wait()

	if !CacheExists(busyPath) {
		t.Error("same-track requests produced no cache entry")
	}
}

// A cancelled request must abort ffmpeg and leave neither a cache entry nor
// a partial ".tmp" file behind.
func TestTranscodeCancelledContext(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "out."+formatAAC.Extension)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := Transcode(ctx, "testdata/hires.flac", dest, formatAAC); err == nil {
		t.Fatal("Transcode with a cancelled context returned nil")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading cache dir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("cache dir contains %d files after cancellation, want 0", len(entries))
	}
}

func TestStereoProfileMatchesOriginMain(t *testing.T) {
	// Exact profile() strings from origin/main before multichannel support.
	cases := []struct {
		name        string
		format      TranscodeFormat
		maxBitRate  int
		wantProfile string
	}{
		{"opus uncapped", formatOpus, 0, "libopus|128k|48000|ogg|"},
		{"opus capped 96", formatOpus, 96, "libopus|96k|48000|ogg||-vbr constrained"},
		{"aac uncapped", formatAAC, 0, "aac|192k|48000|ipod|-movflags frag_keyframe+empty_moov"},
		{"aac capped 96", formatAAC, 96, "aac|96k|48000|ipod|-movflags frag_keyframe+empty_moov"},
		{"mp3 uncapped", formatMP3, 0, "libmp3lame|192k|48000|mp3|"},
		{"mp3 capped 100", formatMP3, 100, "libmp3lame|96k|48000|mp3|"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.format.withChannels(2).withMaxBitRate(tc.maxBitRate)
			if got.profile() != tc.wantProfile {
				t.Errorf("profile() = %q, want %q", got.profile(), tc.wantProfile)
			}
		})
	}
}

func TestWithChannelsAndFFmpegArgs(t *testing.T) {
	t.Run("stereo and lower leave profile and cache key unchanged", func(t *testing.T) {
		for _, ch := range []int{0, 1, 2} {
			for name, base := range transcodeFormats {
				got := base.withChannels(ch)
				if got.profile() != base.profile() {
					t.Errorf("%s ch=%d: profile = %q, want %q", name, ch, got.profile(), base.profile())
				}
				if got.cacheKey() != base.cacheKey() {
					t.Errorf("%s ch=%d: cacheKey = %q, want %q", name, ch, got.cacheKey(), base.cacheKey())
				}
			}
		}
	})

	t.Run("opus surround scales bitrate, sets mapping_family 1 and layout filter", func(t *testing.T) {
		cases := []struct {
			channels    int
			wantBitrate string
		}{
			{4, "192k"},
			{6, "256k"},
			{8, "384k"},
		}
		for _, tc := range cases {
			f := formatOpus.withChannels(tc.channels)
			if f.Bitrate != tc.wantBitrate {
				t.Errorf("opus ch=%d: bitrate = %q, want %q", tc.channels, f.Bitrate, tc.wantBitrate)
			}
			args := f.ffmpegArgs()
			if !hasArgPair(args, "-mapping_family", "1") {
				t.Errorf("opus ch=%d: ffmpegArgs = %v, missing -mapping_family 1", tc.channels, args)
			}
			if !hasArgPair(args, "-af", surroundLayoutFilter(tc.channels)) {
				t.Errorf("opus ch=%d: ffmpegArgs = %v, missing layout filter", tc.channels, args)
			}
			if f.cacheKey() == formatOpus.cacheKey() {
				t.Errorf("opus ch=%d: expected cacheKey to differ from stereo", tc.channels)
			}
		}

		// Capped surround Opus uses hard CBR (-vbr off) while preserving mapping_family 1 and -af.
		capped := formatOpus.withChannels(6).withMaxBitRate(128)
		if capped.Bitrate != "128k" {
			t.Errorf("capped opus 5.1 bitrate = %q, want 128k", capped.Bitrate)
		}
		args := capped.ffmpegArgs()
		if !hasArgPair(args, "-mapping_family", "1") || !hasArgPair(args, "-vbr", "off") || !hasArgPair(args, "-af", "aformat=channel_layouts=5.1") {
			t.Errorf("capped opus 5.1 ffmpegArgs = %v, want -mapping_family 1, -vbr off, and layout filter", args)
		}
	})

	t.Run("aac surround scales bitrate and only filters above 8 channels", func(t *testing.T) {
		for ch, want := range map[int]string{4: "256k", 6: "384k", 8: "512k"} {
			f := formatAAC.withChannels(ch)
			if f.Bitrate != want {
				t.Errorf("aac ch=%d: bitrate = %q, want %q", ch, f.Bitrate, want)
			}
			if slices.Contains(f.ffmpegArgs(), "-af") {
				t.Errorf("aac ch=%d: ffmpegArgs = %v, should not apply layout filter for <=8ch", ch, f.ffmpegArgs())
			}
			if f.cacheKey() == formatAAC.cacheKey() {
				t.Errorf("aac ch=%d: expected cacheKey to differ from stereo", ch)
			}
		}
		f10 := formatAAC.withChannels(10)
		if !hasArgPair(f10.ffmpegArgs(), "-af", "aformat=channel_layouts=7.1") {
			t.Errorf("aac ch=10: ffmpegArgs = %v, missing layout filter", f10.ffmpegArgs())
		}
	})

	t.Run("mp3 surround explicitly downmixes with -ac 2", func(t *testing.T) {
		f := formatMP3.withChannels(6)
		if f.Bitrate != "192k" {
			t.Errorf("mp3 ch=6 bitrate = %q, want 192k", f.Bitrate)
		}
		if args := f.ffmpegArgs(); !hasArgPair(args, "-ac", "2") {
			t.Errorf("mp3 ch=6 ffmpegArgs = %v, missing -ac 2", args)
		}
		if f.cacheKey() == formatMP3.cacheKey() {
			t.Error("mp3 ch=6: expected cacheKey to differ from stereo")
		}
	})
}

func hasArgPair(args []string, flag, val string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == val {
			return true
		}
	}
	return false
}

func TestTranscodeMultichannel(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}

	dir := t.TempDir()
	src51 := filepath.Join(dir, "src51.flac")
	if out, err := exec.Command(
		"ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=f=440:d=2",
		"-filter_complex", "[0]asplit=6[a][b][c][d][e][f];[a][b][c][d][e][f]amerge=inputs=6,channelmap=channel_layout=5.1",
		"-c:a", "flac", src51,
	).CombinedOutput(); err != nil {
		t.Fatalf("generating 5.1 source: %v: %s", err, out)
	}

	for _, tc := range []struct {
		name     string
		format   TranscodeFormat
		wantCh   int
		wantMats []string
	}{
		{"opus 5.1", formatOpus.withChannels(6), 6, []string{"5.1", "5.1(side)"}},
		{"aac 5.1", formatAAC.withChannels(6), 6, []string{"5.1", "5.1(side)"}},
		{"mp3 downmixes to stereo", formatMP3.withChannels(6), 2, []string{"stereo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+"."+tc.format.Extension)
			if err := Transcode(context.Background(), src51, dest, tc.format); err != nil {
				t.Fatalf("Transcode: %v", err)
			}
			ch, layout := probeChannels(t, dest)
			if ch != tc.wantCh {
				t.Errorf("channels = %d, want %d (layout=%q)", ch, tc.wantCh, layout)
			}
			if !slices.Contains(tc.wantMats, layout) {
				t.Errorf("channel_layout = %q, want one of %v", layout, tc.wantMats)
			}
		})
	}
}

func TestTranscodeSurroundLayouts(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}

	dir := t.TempDir()
	cases := []struct {
		name      string
		buildArg  []string
		srcCh     int
		opusCh    int
		aacCh     int
		aacLayout string
	}{
		{"2.1", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=2.1", "-c:a", "pcm_s16le"}, 3, 3, 3, "2.1"},
		{"3.0", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=3.0", "-c:a", "pcm_s16le"}, 3, 3, 3, "3.0"},
		{"3.1", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=3.1", "-c:a", "pcm_s16le"}, 4, 4, 4, "3.1"},
		{"4.0", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=4.0", "-c:a", "pcm_s16le"}, 4, 4, 4, "4.0"},
		{"4.1", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=4.1", "-c:a", "pcm_s16le"}, 5, 5, 5, "4.1"},
		{"quad", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=quad", "-c:a", "pcm_s16le"}, 4, 4, 4, "quad"},
		{"5.0", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=5.0", "-c:a", "pcm_s16le"}, 5, 5, 5, "5.0"},
		{"5.0_side", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=5.0(side)", "-c:a", "pcm_s16le"}, 5, 5, 5, "5.0"},
		{"5.1", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=5.1", "-c:a", "pcm_s16le"}, 6, 6, 6, "5.1"},
		{"5.1_side", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=5.1(side)", "-c:a", "pcm_s16le"}, 6, 6, 6, "5.1"},
		{"6.1", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=6.1", "-c:a", "pcm_s16le"}, 7, 7, 7, "6.1(back)"},
		{"6.1_back", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=6.1(back)", "-c:a", "pcm_s16le"}, 7, 7, 7, "6.1(back)"},
		{"7.1", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=7.1", "-c:a", "pcm_s16le"}, 8, 8, 8, "7.1"},
		{"7.1_wide", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-af", "aformat=channel_layouts=7.1(wide)", "-c:a", "pcm_s16le"}, 8, 8, 8, "7.1(wide)"},
		{"10ch", []string{"-f", "lavfi", "-i", "anullsrc=r=48000:cl=10c:d=0.5", "-c:a", "pcm_s16le"}, 10, 8, 8, "7.1"},
		{"16ch", []string{"-f", "lavfi", "-i", "anullsrc=r=48000:cl=16c:d=0.5", "-c:a", "pcm_s16le"}, 16, 8, 8, "7.1"},
		{"ac3_5.1_side", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-filter_complex", "[0]asplit=6[a][b][c][d][e][f];[a][b][c][d][e][f]amerge=inputs=6,channelmap=channel_layout=5.1", "-c:a", "ac3"}, 6, 6, 6, "5.1"},
		{"eac3_5.1_side", []string{"-f", "lavfi", "-i", "sine=f=440:d=0.5", "-filter_complex", "[0]asplit=6[a][b][c][d][e][f];[a][b][c][d][e][f]amerge=inputs=6,channelmap=channel_layout=5.1", "-c:a", "eac3"}, 6, 6, 6, "5.1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ext := "wav"
			switch tc.name {
			case "ac3_5.1_side":
				ext = "ac3"
			case "eac3_5.1_side":
				ext = "eac3"
			}
			src := filepath.Join(dir, tc.name+"."+ext)
			args := append([]string{"-v", "error", "-y"}, tc.buildArg...)
			args = append(args, src)
			if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
				t.Fatalf("generating %s: %v: %s", tc.name, err, out)
			}

			opusDest := filepath.Join(dir, tc.name+".opus")
			if err := Transcode(context.Background(), src, opusDest, formatOpus.withChannels(tc.srcCh)); err != nil {
				t.Fatalf("opus transcode %s: %v", tc.name, err)
			}
			if ch, layout := probeChannels(t, opusDest); ch != tc.opusCh {
				t.Errorf("opus %s: channels = %d (%s), want %d", tc.name, ch, layout, tc.opusCh)
			}

			aacDest := filepath.Join(dir, tc.name+".m4a")
			if err := Transcode(context.Background(), src, aacDest, formatAAC.withChannels(tc.srcCh)); err != nil {
				t.Fatalf("aac transcode %s: %v", tc.name, err)
			}
			// ffmpeg before 9 reads non-standard AAC layouts back from MP4 as
			// "unknown"; the channel count is what proves nothing was dropped.
			if ch, layout := probeChannels(t, aacDest); ch != tc.aacCh || (layout != tc.aacLayout && layout != "unknown") {
				t.Errorf("aac %s: got (%d, %q), want (%d, %q)", tc.name, ch, layout, tc.aacCh, tc.aacLayout)
			}
		})
	}
}

func TestTranscodeOpusSurroundHardCBR(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src51.flac")
	if out, err := exec.Command(
		"ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=f=440:d=5",
		"-filter_complex", "[0]asplit=6[a][b][c][d][e][f];[a][b][c][d][e][f]amerge=inputs=6,channelmap=channel_layout=5.1",
		"-c:a", "flac", src,
	).CombinedOutput(); err != nil {
		t.Fatalf("generating 5.1 source: %v: %s", err, out)
	}

	for maxBitRate, target := range map[int]int{32: 32000, 128: 128000} {
		dest := filepath.Join(dir, strconv.Itoa(maxBitRate)+".opus")
		if err := Transcode(context.Background(), src, dest, formatOpus.withChannels(6).withMaxBitRate(maxBitRate)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(dest)
		if err != nil {
			t.Fatal(err)
		}
		// Allow small Ogg container overhead (up to 3 kbps) without VBR overshoot.
		if bps := probeBitRate(t, data, "opus"); bps > target+3000 || bps < target-4000 {
			t.Errorf("maxBitRate=%d: surround opus bit_rate = %d bps, want about %d", maxBitRate, bps, target)
		}
	}
}

func probeChannels(t *testing.T, path string) (int, string) {
	t.Helper()
	out, err := exec.Command(
		"ffprobe", "-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=channels,channel_layout",
		"-of", "csv=p=0",
		path,
	).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	parts := strings.Split(strings.TrimSpace(string(out)), ",")
	if len(parts) != 2 {
		t.Fatalf("unexpected ffprobe output %q", out)
	}
	ch, err := strconv.Atoi(parts[0])
	if err != nil {
		t.Fatalf("parsing channels %q: %v", parts[0], err)
	}
	return ch, parts[1]
}
