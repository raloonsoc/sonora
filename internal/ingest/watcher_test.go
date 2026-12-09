package ingest

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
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

func ingestTaggedFile(t *testing.T, queries *sqlc.Queries, path, artist, album string) {
	t.Helper()
	writeTaggedFLAC(t, path, map[string]string{"title": "Song", "artist": artist, "album": album})
	if err := ProcessFile(t.Context(), path, queries, t.TempDir()); err != nil {
		t.Fatalf("ProcessFile %s: %v", path, err)
	}
}

func trackPaths(t *testing.T, queries *sqlc.Queries) map[string]bool {
	t.Helper()
	paths, err := queries.ListTrackPaths(t.Context())
	if err != nil {
		t.Fatalf("ListTrackPaths: %v", err)
	}
	set := make(map[string]bool, len(paths))
	for _, p := range paths {
		set[p] = true
	}
	return set
}

func albumCount(t *testing.T, queries *sqlc.Queries) int {
	t.Helper()
	albums, err := queries.ListAlbumsAlphabetical(t.Context(), sqlc.ListAlbumsAlphabeticalParams{Limit: 100})
	if err != nil {
		t.Fatalf("ListAlbumsAlphabetical: %v", err)
	}
	return len(albums)
}

func TestScanLibrary_RemovesTracksAndEmptyAlbumsOfDeletedFiles(t *testing.T) {
	queries := testQueries(t)
	root := t.TempDir()
	kept := filepath.Join(root, "kept", "01.flac")
	deleted := filepath.Join(root, "deleted", "01.flac")
	for _, p := range []string{kept, deleted} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ingestTaggedFile(t, queries, kept, "Kept Artist", "Kept Album")
	ingestTaggedFile(t, queries, deleted, "Deleted Artist", "Deleted Album")

	if err := os.Remove(deleted); err != nil {
		t.Fatal(err)
	}
	if err := scanLibrary(t.Context(), root, queries, make(chan string, 1), nil); err != nil {
		t.Fatalf("scanLibrary: %v", err)
	}

	paths := trackPaths(t, queries)
	if paths[deleted] {
		t.Error("track of the deleted file is still in the database")
	}
	if !paths[kept] {
		t.Error("track of an existing file was removed")
	}
	if got := albumCount(t, queries); got != 1 {
		t.Errorf("got %d albums, want 1 (the emptied album should be removed)", got)
	}
}

func TestScanLibrary_KeepsTracksWhenLibraryIsEmpty(t *testing.T) {
	queries := testQueries(t)
	root := t.TempDir()
	path := filepath.Join(root, "01.flac")
	ingestTaggedFile(t, queries, path, "Some Artist", "Some Album")

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := scanLibrary(t.Context(), root, queries, make(chan string, 1), nil); err != nil {
		t.Fatalf("scanLibrary: %v", err)
	}

	if !trackPaths(t, queries)[path] {
		t.Error("tracks were removed although the library looked unmounted")
	}
}

func TestScanLibrary_KeepsTracksOutsideTheLibraryRoot(t *testing.T) {
	queries := testQueries(t)
	root := t.TempDir()
	ingestTaggedFile(t, queries, filepath.Join(root, "01.flac"), "Inside Artist", "Inside Album")
	outside := filepath.Join(t.TempDir(), "01.flac")
	ingestTaggedFile(t, queries, outside, "Outside Artist", "Outside Album")

	if err := os.Remove(outside); err != nil {
		t.Fatal(err)
	}
	if err := scanLibrary(t.Context(), root, queries, make(chan string, 1), nil); err != nil {
		t.Fatalf("scanLibrary: %v", err)
	}

	if !trackPaths(t, queries)[outside] {
		t.Error("a track outside the scanned library root was removed")
	}
}
