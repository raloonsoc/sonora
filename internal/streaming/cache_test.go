package streaming

import (
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCachePathIncludesEncodingProfile(t *testing.T) {
	base := CachePath("/cache", "track-id", formatOpus)

	if filepath.Dir(base) != "/cache" {
		t.Errorf("cache dir = %q, want %q", filepath.Dir(base), "/cache")
	}
	if ext := filepath.Ext(base); ext != ".opus" {
		t.Errorf("extension = %q, want .opus", ext)
	}
	if !strings.HasPrefix(filepath.Base(base), "track-id-") {
		t.Errorf("file name %q does not start with the track id", filepath.Base(base))
	}
	if again := CachePath("/cache", "track-id", formatOpus); again != base {
		t.Errorf("cache path is not stable: %q != %q", again, base)
	}

	otherBitrate := formatOpus
	otherBitrate.Bitrate = "256k"
	if got := CachePath("/cache", "track-id", otherBitrate); got == base {
		t.Error("changing the bitrate did not change the cache path")
	}

	otherRate := formatOpus
	otherRate.SampleRate = 44100
	if got := CachePath("/cache", "track-id", otherRate); got == base {
		t.Error("changing the sample rate did not change the cache path")
	}

	if CachePath("/cache", "track-id", formatAAC) == base {
		t.Error("different formats share a cache path")
	}
}

func TestLockForPathSerializesSamePath(t *testing.T) {
	const goroutines = 16

	var active atomic.Int32
	var peak atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release := lockForPath("same-path")
			defer release()

			current := active.Add(1)
			for {
				old := peak.Load()
				if current <= old || peak.CompareAndSwap(old, current) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			active.Add(-1)
		}()
	}
	wg.Wait()

	if got := peak.Load(); got != 1 {
		t.Errorf("%d goroutines held the same path lock at once, want 1", got)
	}

	pathLocksMu.Lock()
	defer pathLocksMu.Unlock()
	if len(pathLocks) != 0 {
		t.Errorf("%d path locks left registered after all releases, want 0", len(pathLocks))
	}
}
