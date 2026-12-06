package streaming

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
