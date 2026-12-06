package ingest

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchLibrary_InitializesScanCountFromLibrary(t *testing.T) {
	queries := testQueries(t)
	createArtistWithTrack(t, queries, "Existing Artist")
	dir := t.TempDir()
	status := NewScanStatus()

	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := WatchLibrary(t.Context(), dir, time.Hour, queries, make(chan string), nil, status); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { <-done })

	deadline := time.Now().Add(2 * time.Second)
	for {
		scanning, count := status.Status()
		if !scanning && count == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan status = (%v, %d), want (false, 1)", scanning, count)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWatchLibrary_DetectsNewFile(t *testing.T) {
	queries := testQueries(t)
	dir := t.TempDir()
	processed := make(chan string)

	// t.Context() is cancelled when the test ends, so the watcher goroutine
	// stops before t.TempDir() is removed and before the pool is closed —
	// otherwise it keeps polling a deleted directory and logs after the test
	// has completed, which panics.
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := WatchLibrary(t.Context(), dir, 50*time.Millisecond, queries, processed, nil, nil); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { <-done })

	filePath := filepath.Join(dir, "new-track.flac")
	if err := os.WriteFile(filePath, []byte("fake audio data"), 0o644); err != nil {
		t.Fatalf("writing test file: %v", err)
	}

	select {
	case gotPath := <-processed:
		if gotPath != filePath {
			t.Errorf("processed path = %q, want %q", gotPath, filePath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for file to be picked up")
	}
}

func TestWatchLibrary_IgnoresNonAudioFiles(t *testing.T) {
	queries := testQueries(t)
	dir := t.TempDir()
	processed := make(chan string)

	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := WatchLibrary(t.Context(), dir, 50*time.Millisecond, queries, processed, nil, nil); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { <-done })

	if err := os.WriteFile(filepath.Join(dir, "cover.jpg"), []byte("not audio"), 0o644); err != nil {
		t.Fatalf("writing test file: %v", err)
	}

	select {
	case gotPath := <-processed:
		t.Errorf("received unexpected notification for non-audio file: %q", gotPath)
	case <-time.After(300 * time.Millisecond):
		// expected: no notification
	}
}

func TestWatchLibrary_TriggerStartsScanAndUpdatesStatus(t *testing.T) {
	queries := testQueries(t)
	dir := t.TempDir()
	processed := make(chan string)
	trigger := make(chan struct{}, 1)
	status := NewScanStatus()

	done := make(chan struct{})
	go func() {
		defer close(done)
		// A long interval proves the trigger, not the ticker, starts the scan.
		if err := WatchLibrary(t.Context(), dir, time.Hour, queries, processed, trigger, status); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { <-done })

	filePath := filepath.Join(dir, "new-track.flac")
	if err := os.WriteFile(filePath, []byte("fake audio data"), 0o644); err != nil {
		t.Fatalf("writing test file: %v", err)
	}

	trigger <- struct{}{}

	select {
	case gotPath := <-processed:
		if gotPath != filePath {
			t.Errorf("processed path = %q, want %q", gotPath, filePath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the triggered scan")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		scanning, count := status.Status()
		if !scanning && count == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan status = (%v, %d), want (false, 1)", scanning, count)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
