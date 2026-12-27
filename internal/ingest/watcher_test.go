package ingest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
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

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dbURL := os.Getenv("SONORA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("SONORA_TEST_DATABASE_URL not set, skipping test that needs postgres")
	}

	pool, err := pgxpool.New(t.Context(), dbURL)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestScanLibrary_DetectsModifiedFileAndPreservesTrackState(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, "TRUNCATE tracks, albums, artists, playlists, starred_items, users CASCADE"); err != nil {
		t.Fatalf("truncating tables: %v", err)
	}
	queries := sqlc.New(pool)

	root := t.TempDir()
	coverDir := t.TempDir()
	path := filepath.Join(root, "01.flac")
	writeTaggedFLAC(t, path, map[string]string{
		"title":  "Original Title",
		"artist": "Test Artist",
		"album":  "Test Album",
		"genre":  "Rock",
	})
	if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
		t.Fatalf("initial ProcessFile: %v", err)
	}

	orig, err := queries.GetTrackByPath(ctx, path)
	if err != nil {
		t.Fatalf("GetTrackByPath: %v", err)
	}
	if err := queries.ScrobbleTrack(ctx, sqlc.ScrobbleTrackParams{ID: orig.ID}); err != nil {
		t.Fatalf("ScrobbleTrack: %v", err)
	}
	user, err := queries.CreateUser(ctx, sqlc.CreateUserParams{
		Username:                  "listener",
		PasswordEncrypted:         []byte("hash"),
		PasswordSubsonicEncrypted: []byte("enc"),
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	playlist, err := queries.CreatePlaylist(ctx, sqlc.CreatePlaylistParams{
		Name:    "Favorites",
		OwnerID: user.ID,
	})
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if _, err := queries.AddPlaylistTrack(ctx, sqlc.AddPlaylistTrackParams{
		PlaylistID: playlist.ID,
		TrackID:    orig.ID,
		Position:   0,
	}); err != nil {
		t.Fatalf("AddPlaylistTrack: %v", err)
	}
	if err := queries.StarItem(ctx, sqlc.StarItemParams{
		UserID:   user.ID,
		ItemType: "track",
		ItemID:   orig.ID,
	}); err != nil {
		t.Fatalf("StarItem: %v", err)
	}

	// Rewrite with updated tags and bump mtime explicitly without sleeping.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeTaggedFLAC(t, path, map[string]string{
		"title":  "Updated Title",
		"artist": "Test Artist",
		"album":  "Test Album",
		"genre":  "Jazz",
	})
	newTime := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, newTime, newTime); err != nil {
		t.Fatal(err)
	}

	processed := make(chan string, 1)
	if err := scanLibrary(ctx, root, queries, processed, nil); err != nil {
		t.Fatalf("scanLibrary: %v", err)
	}
	select {
	case got := <-processed:
		if got != path {
			t.Fatalf("processed path = %q, want %q", got, path)
		}
	default:
		t.Fatal("expected modified file to be sent to processed")
	}

	if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
		t.Fatalf("re-ingest ProcessFile: %v", err)
	}

	updated, err := queries.GetTrackByPath(ctx, path)
	if err != nil {
		t.Fatalf("GetTrackByPath after re-ingest: %v", err)
	}
	if updated.ID != orig.ID {
		t.Errorf("track ID changed: got %s, want %s", updated.ID, orig.ID)
	}
	if updated.Title != "Updated Title" {
		t.Errorf("title = %q, want %q", updated.Title, "Updated Title")
	}
	if updated.Genre != "Jazz" {
		t.Errorf("genre = %q, want %q", updated.Genre, "Jazz")
	}
	if updated.PlayCount != 1 {
		t.Errorf("play_count = %d, want 1", updated.PlayCount)
	}
	if !updated.LastPlayedAt.Valid {
		t.Error("last_played_at should be preserved")
	}
	plTracks, err := queries.ListPlaylistTracks(ctx, playlist.ID)
	if err != nil {
		t.Fatalf("ListPlaylistTracks: %v", err)
	}
	if len(plTracks) != 1 || plTracks[0].TrackID != orig.ID {
		t.Errorf("playlist entry lost after re-ingest: %+v", plTracks)
	}
	if _, err := queries.GetStarredAt(ctx, sqlc.GetStarredAtParams{
		UserID:   user.ID,
		ItemType: "track",
		ItemID:   orig.ID,
	}); err != nil {
		t.Errorf("star lost after re-ingest: %v", err)
	}
}

func TestScanLibrary_SkipsUnchangedFile(t *testing.T) {
	queries := testQueries(t)
	root := t.TempDir()
	path := filepath.Join(root, "01.flac")
	ingestTaggedFile(t, queries, path, "Artist", "Album")

	processed := make(chan string, 1)
	if err := scanLibrary(t.Context(), root, queries, processed, nil); err != nil {
		t.Fatalf("scanLibrary: %v", err)
	}
	select {
	case got := <-processed:
		t.Fatalf("unchanged file %q should not be resent", got)
	default:
	}
}

func TestScanLibrary_NullModTimeBaseline(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, "TRUNCATE tracks, albums, artists CASCADE"); err != nil {
		t.Fatalf("truncating tables: %v", err)
	}
	queries := sqlc.New(pool)

	root := t.TempDir()
	path := filepath.Join(root, "01.flac")
	ingestTaggedFile(t, queries, path, "Artist", "Album")

	if _, err := pool.Exec(ctx, "UPDATE tracks SET file_mod_time = NULL WHERE path = $1", path); err != nil {
		t.Fatalf("clearing file_mod_time: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	processed := make(chan string, 1)
	if err := scanLibrary(ctx, root, queries, processed, nil); err != nil {
		t.Fatalf("scanLibrary: %v", err)
	}
	select {
	case got := <-processed:
		t.Fatalf("baseline row with matching size %q should not be resent", got)
	default:
	}

	tr, err := queries.GetTrackByPath(ctx, path)
	if err != nil {
		t.Fatalf("GetTrackByPath: %v", err)
	}
	if !tr.FileModTime.Valid || tr.FileModTime.Int64 != info.ModTime().UnixNano() {
		t.Errorf("file_mod_time = %v, want %d", tr.FileModTime, info.ModTime().UnixNano())
	}
}

func TestAudioExtensions_AcceptsMultichannelContainers(t *testing.T) {
	for _, ext := range []string{".flac", ".mp3", ".m4a", ".aac", ".opus", ".ogg", ".wav", ".mka", ".mp4"} {
		if !audioExtensions[ext] {
			t.Errorf("audioExtensions[%q] = false, want true", ext)
		}
	}
	for _, ext := range []string{".ac3", ".eac3", ".ec3"} {
		if audioExtensions[ext] {
			t.Errorf("audioExtensions[%q] = true, want false", ext)
		}
	}
}

func TestScanLibrary_SkipsVideoRejectedFileUntilModTimeChanges(t *testing.T) {
	queries := testQueries(t)
	root := t.TempDir()
	path := filepath.Join(root, "movie.mp4")
	if err := os.WriteFile(path, []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	status := NewScanStatus()
	status.MarkVideoSkipped(path, info.ModTime().UnixNano(), info.Size())
	// Deleted/renamed path should be pruned after the walk.
	status.MarkVideoSkipped(filepath.Join(root, "deleted.mp4"), 123, 456)

	processed := make(chan string, 1)
	if err := scanLibrary(t.Context(), root, queries, processed, status); err != nil {
		t.Fatalf("scanLibrary: %v", err)
	}
	select {
	case got := <-processed:
		t.Fatalf("skipped video file %q should not be resent while mtime and size are unchanged", got)
	default:
	}
	if status.hasSkippedVideo(filepath.Join(root, "deleted.mp4")) {
		t.Error("expected deleted path to be pruned from skippedVideos")
	}

	// Same mtime, different size invalidates skip entry.
	origTime := info.ModTime()
	if err := os.WriteFile(path, []byte("different size audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, origTime, origTime); err != nil {
		t.Fatal(err)
	}
	if err := scanLibrary(t.Context(), root, queries, processed, status); err != nil {
		t.Fatalf("scanLibrary after size change: %v", err)
	}
	select {
	case got := <-processed:
		if got != path {
			t.Fatalf("processed = %q, want %q", got, path)
		}
	default:
		t.Fatal("expected file to be reconsidered after size change")
	}

	// Re-mark and verify mtime change also invalidates skip entry.
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	status.MarkVideoSkipped(path, info.ModTime().UnixNano(), info.Size())
	newTime := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(path, newTime, newTime); err != nil {
		t.Fatal(err)
	}
	if err := scanLibrary(t.Context(), root, queries, processed, status); err != nil {
		t.Fatalf("scanLibrary after mtime change: %v", err)
	}
	select {
	case got := <-processed:
		if got != path {
			t.Fatalf("processed = %q, want %q", got, path)
		}
	default:
		t.Fatal("expected file to be reconsidered after mtime change")
	}
}

func TestProcessFile_VideoRejectionDeletesExistingTrack(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found")
	}
	queries := testQueries(t)
	ctx := t.Context()
	root := t.TempDir()
	path := filepath.Join(root, "track.mp4")

	// First ingest as audio-only mp4.
	if out, err := exec.Command(
		"ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=f=440:d=1",
		"-c:a", "aac",
		"-metadata", "title=Song",
		"-metadata", "artist=Artist",
		"-metadata", "album=Album",
		path,
	).CombinedOutput(); err != nil {
		t.Fatalf("creating audio mp4: %v: %s", err, out)
	}
	if err := ProcessFile(ctx, path, queries, t.TempDir()); err != nil {
		t.Fatalf("initial ProcessFile: %v", err)
	}
	if !trackPaths(t, queries)[path] {
		t.Fatal("expected track to exist after initial ingest")
	}

	// Replace with a real video file at the same path.
	if out, err := exec.Command(
		"ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=f=440:d=1",
		"-f", "lavfi", "-i", "color=c=red:s=32x32:d=1",
		"-c:a", "aac", "-c:v", "libx264", "-t", "1",
		path,
	).CombinedOutput(); err != nil {
		t.Fatalf("creating video mp4: %v: %s", err, out)
	}
	videoInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	err = ProcessFile(ctx, path, queries, t.TempDir())
	if !errors.Is(err, ErrVideoFile) {
		t.Fatalf("ProcessFile err = %v, want ErrVideoFile", err)
	}
	var videoErr *VideoFileError
	if !errors.As(err, &videoErr) {
		t.Fatalf("ProcessFile err = %T, want *VideoFileError", err)
	}
	if videoErr.ModTime != videoInfo.ModTime().UnixNano() || videoErr.Size != videoInfo.Size() {
		t.Errorf("VideoFileError identity = (%d, %d), want (%d, %d)",
			videoErr.ModTime, videoErr.Size, videoInfo.ModTime().UnixNano(), videoInfo.Size())
	}
	if trackPaths(t, queries)[path] {
		t.Error("existing track row should be deleted when replaced by a video file")
	}
	if got := albumCount(t, queries); got != 0 {
		t.Errorf("got %d albums, want 0 after deleting the only track", got)
	}
}

func TestScanLibrary_NullModTimeDifferentSizeResends(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, "TRUNCATE tracks, albums, artists CASCADE"); err != nil {
		t.Fatalf("truncating tables: %v", err)
	}
	queries := sqlc.New(pool)

	root := t.TempDir()
	path := filepath.Join(root, "01.flac")
	ingestTaggedFile(t, queries, path, "Artist", "Album")

	if _, err := pool.Exec(ctx, "UPDATE tracks SET file_mod_time = NULL, size_bytes = size_bytes + 1 WHERE path = $1", path); err != nil {
		t.Fatalf("updating track row: %v", err)
	}

	processed := make(chan string, 1)
	if err := scanLibrary(ctx, root, queries, processed, nil); err != nil {
		t.Fatalf("scanLibrary: %v", err)
	}
	select {
	case got := <-processed:
		if got != path {
			t.Fatalf("processed = %q, want %q", got, path)
		}
	default:
		t.Fatal("expected NULL row with different size to be resent")
	}
}

func TestScanLibrary_IncompleteIngestIsRetried(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	root := t.TempDir()
	path := filepath.Join(root, "01.flac")
	ingestTaggedFile(t, queries, path, "Artist", "Album")
	// A file dated at the Unix epoch must not be mistaken for the marker.
	epoch := time.Unix(0, 0)
	if err := os.Chtimes(path, epoch, epoch); err != nil {
		t.Fatal(err)
	}

	if err := queries.SetTrackFileModTime(ctx, sqlc.SetTrackFileModTimeParams{
		Path:        path,
		FileModTime: pgtype.Int8{Int64: incompleteModTime, Valid: true},
	}); err != nil {
		t.Fatalf("setting incomplete marker: %v", err)
	}

	processed := make(chan string, 1)
	if err := scanLibrary(ctx, root, queries, processed, nil); err != nil {
		t.Fatalf("scanLibrary: %v", err)
	}
	select {
	case got := <-processed:
		if got != path {
			t.Fatalf("processed = %q, want %q", got, path)
		}
	default:
		t.Fatal("expected file with the incomplete marker to be retried")
	}
}
