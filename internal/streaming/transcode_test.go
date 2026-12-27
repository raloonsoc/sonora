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

	t.Run("opus surround scales bitrate and sets mapping_family 1", func(t *testing.T) {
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
			if f.cacheKey() == formatOpus.cacheKey() {
				t.Errorf("opus ch=%d: expected cacheKey to differ from stereo", tc.channels)
			}
		}

		// withMaxBitRate must keep -mapping_family 1 alongside -vbr constrained.
		capped := formatOpus.withChannels(6).withMaxBitRate(192)
		if capped.Bitrate != "192k" {
			t.Errorf("capped opus 5.1 bitrate = %q, want 192k", capped.Bitrate)
		}
		args := capped.ffmpegArgs()
		if !hasArgPair(args, "-mapping_family", "1") || !hasArgPair(args, "-vbr", "constrained") {
			t.Errorf("capped opus 5.1 ffmpegArgs = %v, want both -mapping_family 1 and -vbr constrained", args)
		}
	})

	t.Run("aac surround scales bitrate", func(t *testing.T) {
		for ch, want := range map[int]string{4: "256k", 6: "384k", 8: "512k"} {
			f := formatAAC.withChannels(ch)
			if f.Bitrate != want {
				t.Errorf("aac ch=%d: bitrate = %q, want %q", ch, f.Bitrate, want)
			}
			if f.cacheKey() == formatAAC.cacheKey() {
				t.Errorf("aac ch=%d: expected cacheKey to differ from stereo", ch)
			}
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
