package ingest

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

func testQueries(t *testing.T) *sqlc.Queries {
	t.Helper()

	dbURL := os.Getenv("SONORA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("SONORA_TEST_DATABASE_URL not set, skipping test that needs postgres")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(ctx, "TRUNCATE tracks, albums, artists CASCADE"); err != nil {
		t.Fatalf("truncating tables: %v", err)
	}

	return sqlc.New(pool)
}

func TestProcessFile_CreatesArtistAlbumTrack(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()
	coverDir := t.TempDir()

	err := ProcessFile(ctx, "testdata/test.flac", queries, coverDir)
	if err != nil {
		t.Fatalf("ProcessFile: %v", err)
	}

	artist, err := queries.GetArtistByName(ctx, "Test Artist")
	if err != nil {
		t.Fatalf("artist was not created: %v", err)
	}

	album, err := queries.GetAlbumByTitleAndArtist(ctx, sqlc.GetAlbumByTitleAndArtistParams{
		Title:    "Test Album",
		ArtistID: artist.ID,
	})
	if err != nil {
		t.Fatalf("album was not created: %v", err)
	}

	tracks, err := queries.ListTracksByAlbum(ctx, album.ID)
	if err != nil {
		t.Fatalf("ListTracksByAlbum: %v", err)
	}
	if len(tracks) != 1 {
		t.Fatalf("got %d tracks, want 1", len(tracks))
	}
	if tracks[0].Title != "Test Song" {
		t.Errorf("track title = %q, want %q", tracks[0].Title, "Test Song")
	}
	if tracks[0].TrackNumber != 3 {
		t.Errorf("track number = %d, want 3", tracks[0].TrackNumber)
	}
	if tracks[0].Channels == 0 {
		t.Error("channels should not be zero")
	}
	if tracks[0].SampleRate == 0 {
		t.Error("sample rate should not be zero")
	}
}

func TestProcessFile_ReusesExistingArtistAndAlbum(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()
	coverDir := t.TempDir()

	if err := ProcessFile(ctx, "testdata/test.flac", queries, coverDir); err != nil {
		t.Fatalf("first ProcessFile: %v", err)
	}
	if err := ProcessFile(ctx, "testdata/test_with_cover.flac", queries, coverDir); err != nil {
		t.Fatalf("second ProcessFile: %v", err)
	}

	artists, err := queries.ListArtists(ctx)
	if err != nil {
		t.Fatalf("ListArtists: %v", err)
	}
	if len(artists) != 1 {
		t.Fatalf("got %d artists, want 1 (should be deduplicated)", len(artists))
	}

	albums, err := queries.ListAlbumsByArtist(ctx, artists[0].ID)
	if err != nil {
		t.Fatalf("ListAlbumsByArtist: %v", err)
	}
	if len(albums) != 1 {
		t.Fatalf("got %d albums, want 1 (should be deduplicated)", len(albums))
	}

	tracks, err := queries.ListTracksByAlbum(ctx, albums[0].ID)
	if err != nil {
		t.Fatalf("ListTracksByAlbum: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("got %d tracks, want 2", len(tracks))
	}
}

func TestProcessFile_ExtractsCoverArt(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()
	coverDir := t.TempDir()

	if err := ProcessFile(ctx, "testdata/test_with_cover.flac", queries, coverDir); err != nil {
		t.Fatalf("ProcessFile: %v", err)
	}

	artist, err := queries.GetArtistByName(ctx, "Test Artist")
	if err != nil {
		t.Fatalf("artist was not created: %v", err)
	}
	album, err := queries.GetAlbumByTitleAndArtist(ctx, sqlc.GetAlbumByTitleAndArtistParams{
		Title:    "Test Album",
		ArtistID: artist.ID,
	})
	if err != nil {
		t.Fatalf("album was not created: %v", err)
	}

	if album.CoverArtPath == "" {
		t.Fatal("album.CoverArtPath was not set")
	}

	info, err := os.Stat(filepath.Join(coverDir, album.ID.String()+".jpg"))
	if err != nil {
		t.Fatalf("cover art file was not written: %v", err)
	}
	if info.Size() == 0 {
		t.Error("cover art file is empty")
	}
}

func TestProcessFile_MissingArtistTag(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()
	coverDir := t.TempDir()

	err := ProcessFile(ctx, "testdata/no_artist.flac", queries, coverDir)
	if err == nil {
		t.Fatal("expected an error for a file missing the artist tag, got nil")
	}
}

func writeTaggedFLAC(t *testing.T, path string, tags map[string]string) {
	t.Helper()

	args := []string{"-v", "error", "-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo", "-t", "1"}
	for k, v := range tags {
		args = append(args, "-metadata", k+"="+v)
	}
	args = append(args, path)

	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("generating %s: %v\n%s", path, err, out)
	}
}

func TestProcessFile_GroupsSameDirectoryAlbumWithoutAlbumArtistTag(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()
	dir := t.TempDir()

	files := []struct {
		name, artist, track string
	}{
		{"02.flac", "Main Artist feat. Guest", "2"},
		{"01.flac", "Main Artist", "1"},
		{"03.flac", "Main Artist", "3"},
	}
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		writeTaggedFLAC(t, path, map[string]string{
			"title":  "Song " + f.track,
			"artist": f.artist,
			"album":  "Shared Album",
			"track":  f.track,
		})
		if err := ProcessFile(ctx, path, queries, t.TempDir()); err != nil {
			t.Fatalf("ProcessFile %s: %v", f.name, err)
		}
	}

	mainArtist, err := queries.GetArtistByName(ctx, "Main Artist")
	if err != nil {
		t.Fatalf("GetArtistByName: %v", err)
	}
	album, err := queries.GetAlbumByTitleAndArtist(ctx, sqlc.GetAlbumByTitleAndArtistParams{
		Title:    "Shared Album",
		ArtistID: mainArtist.ID,
	})
	if err != nil {
		t.Fatalf("album is not credited to the most frequent artist: %v", err)
	}

	tracks, err := queries.ListTracksByAlbum(ctx, album.ID)
	if err != nil {
		t.Fatalf("ListTracksByAlbum: %v", err)
	}
	if len(tracks) != len(files) {
		t.Fatalf("got %d tracks in the album, want %d (album was forked)", len(tracks), len(files))
	}
}

func TestProcessFile_KeepsSameTitleAlbumsInDifferentDirectoriesApart(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()

	for _, artist := range []string{"First Artist", "Second Artist"} {
		path := filepath.Join(t.TempDir(), "01.flac")
		writeTaggedFLAC(t, path, map[string]string{
			"title":  "Song",
			"artist": artist,
			"album":  "Greatest Hits",
		})
		if err := ProcessFile(ctx, path, queries, t.TempDir()); err != nil {
			t.Fatalf("ProcessFile %s: %v", artist, err)
		}
	}

	for _, name := range []string{"First Artist", "Second Artist"} {
		artist, err := queries.GetArtistByName(ctx, name)
		if err != nil {
			t.Fatalf("GetArtistByName %s: %v", name, err)
		}
		if _, err := queries.GetAlbumByTitleAndArtist(ctx, sqlc.GetAlbumByTitleAndArtistParams{
			Title:    "Greatest Hits",
			ArtistID: artist.ID,
		}); err != nil {
			t.Fatalf("%s lost their own album: %v", name, err)
		}
	}
}

func TestProcessFile_GroupsFolderWhenAlbumArtistOnlyRepeatsTrackArtist(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()
	dir := t.TempDir()

	for i, artist := range []string{"roomtrash6", "yyy891", "yyy891", "8BELIAL"} {
		path := filepath.Join(dir, strconv.Itoa(i+1)+".flac")
		writeTaggedFLAC(t, path, map[string]string{
			"title":        "Song " + strconv.Itoa(i+1),
			"artist":       artist,
			"album_artist": artist,
			"album":        "Mixtape",
			"date":         "2024-05-03",
			"track":        strconv.Itoa(i + 1),
		})
		if err := ProcessFile(ctx, path, queries, t.TempDir()); err != nil {
			t.Fatalf("ProcessFile %s: %v", path, err)
		}
	}

	albums, err := queries.ListAlbumsAlphabetical(ctx, sqlc.ListAlbumsAlphabeticalParams{Limit: 10})
	if err != nil {
		t.Fatalf("ListAlbumsAlphabetical: %v", err)
	}
	if len(albums) != 1 || albums[0].SongCount != 4 {
		t.Fatalf("got %d albums, want 1 album with 4 songs", len(albums))
	}
	artist, err := queries.GetArtist(ctx, albums[0].ArtistID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if artist.Name != "yyy891" {
		t.Errorf("album artist = %q, want the most frequent artist yyy891", artist.Name)
	}
}

func TestProcessFile_KeepsSameTitleAlbumsOfDifferentYearsInOneFolderApart(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()
	dir := t.TempDir()

	for _, f := range []struct{ artist, date string }{{"Queen", "1981"}, {"ABBA", "1992"}} {
		path := filepath.Join(dir, f.artist+".flac")
		writeTaggedFLAC(t, path, map[string]string{
			"title":        "Song",
			"artist":       f.artist,
			"album_artist": f.artist,
			"album":        "Greatest Hits",
			"date":         f.date,
		})
		if err := ProcessFile(ctx, path, queries, t.TempDir()); err != nil {
			t.Fatalf("ProcessFile %s: %v", path, err)
		}
	}

	albums, err := queries.ListAlbumsAlphabetical(ctx, sqlc.ListAlbumsAlphabeticalParams{Limit: 10})
	if err != nil {
		t.Fatalf("ListAlbumsAlphabetical: %v", err)
	}
	if len(albums) != 2 {
		t.Fatalf("got %d albums, want 2 (different years must not merge)", len(albums))
	}
}

func writeFLACWithCover(t *testing.T, path, color string, tags map[string]string) {
	t.Helper()

	cover := filepath.Join(t.TempDir(), "cover.jpg")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "color=c="+color+":s=64x64:d=1", "-frames:v", "1", cover).CombinedOutput(); err != nil {
		t.Fatalf("generating cover %s: %v\n%s", color, err, out)
	}
	args := []string{
		"-v", "error", "-y",
		"-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo",
		"-i", cover,
		"-t", "1",
		"-map", "0:a", "-map", "1:v",
		"-c:v", "copy",
		"-disposition:v:0", "attached_pic",
	}
	for k, v := range tags {
		args = append(args, "-metadata", k+"="+v)
	}
	args = append(args, path)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("generating %s with cover: %v\n%s", path, err, out)
	}
}

func TestProcessFile_ReingestUpdatesCoverArt(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	coverDir := t.TempDir()
	path := filepath.Join(t.TempDir(), "01.flac")
	tags := map[string]string{"title": "Song", "artist": "Artist", "album": "Album"}

	writeFLACWithCover(t, path, "red", tags)
	if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
		t.Fatalf("initial ProcessFile: %v", err)
	}
	tr, err := queries.GetTrackByPath(ctx, path)
	if err != nil {
		t.Fatalf("GetTrackByPath: %v", err)
	}
	coverPath := filepath.Join(coverDir, tr.AlbumID.String()+".jpg")
	firstCover, err := os.ReadFile(coverPath)
	if err != nil {
		t.Fatalf("reading first cover: %v", err)
	}

	writeFLACWithCover(t, path, "blue", tags)
	if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
		t.Fatalf("re-ingest ProcessFile: %v", err)
	}
	secondCover, err := os.ReadFile(coverPath)
	if err != nil {
		t.Fatalf("reading second cover: %v", err)
	}
	if bytes.Equal(firstCover, secondCover) {
		t.Error("cover art was not replaced on re-ingest")
	}
}

func TestProcessFile_FailedCoverExtractionKeepsExistingCover(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	coverDir := t.TempDir()
	path := filepath.Join(t.TempDir(), "01.flac")
	tags := map[string]string{"title": "Song", "artist": "Artist", "album": "Album"}

	writeFLACWithCover(t, path, "red", tags)
	if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
		t.Fatalf("initial ProcessFile: %v", err)
	}
	tr, err := queries.GetTrackByPath(ctx, path)
	if err != nil {
		t.Fatalf("GetTrackByPath: %v", err)
	}
	coverPath := filepath.Join(coverDir, tr.AlbumID.String()+".jpg")
	origCover, err := os.ReadFile(coverPath)
	if err != nil {
		t.Fatalf("reading original cover: %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeTaggedFLAC(t, path, tags)
	if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
		t.Fatalf("re-ingest ProcessFile without cover: %v", err)
	}

	afterCover, err := os.ReadFile(coverPath)
	if err != nil {
		t.Fatalf("existing cover was removed after failed extraction: %v", err)
	}
	if !bytes.Equal(origCover, afterCover) {
		t.Error("existing cover was modified after failed extraction")
	}
}

func TestProcessFile_ReingestUpdatesTrackArtists(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "01.flac")
	coverDir := t.TempDir()

	writeTaggedFLAC(t, path, map[string]string{
		"title":  "Song",
		"artist": "Alpha feat. Beta",
		"album":  "Album",
	})
	if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
		t.Fatalf("initial ProcessFile: %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeTaggedFLAC(t, path, map[string]string{
		"title":  "Song",
		"artist": "Gamma, Alpha",
		"album":  "Album",
	})
	if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
		t.Fatalf("re-ingest ProcessFile: %v", err)
	}

	tr, err := queries.GetTrackByPath(ctx, path)
	if err != nil {
		t.Fatalf("GetTrackByPath: %v", err)
	}
	artists, err := queries.ListArtistsByTrack(ctx, tr.ID)
	if err != nil {
		t.Fatalf("ListArtistsByTrack: %v", err)
	}
	if len(artists) != 2 || artists[0].Name != "Gamma" || artists[1].Name != "Alpha" {
		names := make([]string, len(artists))
		for i, a := range artists {
			names[i] = a.Name
		}
		t.Fatalf("track_artists = %v, want [Gamma Alpha]", names)
	}
}

func TestProcessFile_ReingestAlbumMoveRemovesEmptyAlbum(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "01.flac")
	coverDir := t.TempDir()

	writeTaggedFLAC(t, path, map[string]string{
		"title":  "Song",
		"artist": "Artist",
		"album":  "Old Album",
	})
	if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
		t.Fatalf("initial ProcessFile: %v", err)
	}
	orig, err := queries.GetTrackByPath(ctx, path)
	if err != nil {
		t.Fatalf("GetTrackByPath: %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeTaggedFLAC(t, path, map[string]string{
		"title":  "Song",
		"artist": "Artist",
		"album":  "New Album",
	})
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
	if updated.AlbumID == orig.AlbumID {
		t.Fatal("track did not move to new album")
	}
	if _, err := queries.GetAlbum(ctx, orig.AlbumID); err == nil {
		t.Error("emptied old album was not deleted")
	}
}

func TestProcessFile_ReingestWholeAlbumArtistTypoFix(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	dir := t.TempDir()
	coverDir := t.TempDir()

	files := []string{"01.flac", "02.flac"}
	for i, name := range files {
		path := filepath.Join(dir, name)
		writeTaggedFLAC(t, path, map[string]string{
			"title":  "Song " + strconv.Itoa(i+1),
			"artist": "Typo Artst",
			"album":  "My Album",
			"track":  strconv.Itoa(i + 1),
		})
		if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
			t.Fatalf("initial ProcessFile %s: %v", name, err)
		}
	}

	for i, name := range files {
		path := filepath.Join(dir, name)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		writeTaggedFLAC(t, path, map[string]string{
			"title":  "Song " + strconv.Itoa(i+1),
			"artist": "Right Artist",
			"album":  "My Album",
			"track":  strconv.Itoa(i + 1),
		})
		if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
			t.Fatalf("re-ingest ProcessFile %s: %v", name, err)
		}
	}

	albums, err := queries.ListAlbumsAlphabetical(ctx, sqlc.ListAlbumsAlphabeticalParams{Limit: 10})
	if err != nil {
		t.Fatalf("ListAlbumsAlphabetical: %v", err)
	}
	if len(albums) != 1 || albums[0].SongCount != 2 {
		t.Fatalf("got %d albums, want 1 album with 2 songs", len(albums))
	}
	artist, err := queries.GetArtist(ctx, albums[0].ArtistID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if artist.Name != "Right Artist" {
		t.Errorf("album artist = %q, want %q", artist.Name, "Right Artist")
	}
}

func TestProcessFile_ReingestYearFixOnVariousArtistsDoesNotSplit(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	dir := t.TempDir()
	coverDir := t.TempDir()

	initial := []struct{ name, artist, track string }{
		{"01.flac", "Artist One", "1"},
		{"02.flac", "Artist Two", "2"},
	}
	for _, f := range initial {
		path := filepath.Join(dir, f.name)
		writeTaggedFLAC(t, path, map[string]string{
			"title":  "Song " + f.track,
			"artist": f.artist,
			"album":  "VA Compilation",
			"date":   "2020",
			"track":  f.track,
		})
		if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
			t.Fatalf("initial ProcessFile %s: %v", f.name, err)
		}
	}

	// Fix year on the non-primary-artist track first (02.flac), then 01.flac.
	for _, f := range []struct{ name, artist, track string }{initial[1], initial[0]} {
		path := filepath.Join(dir, f.name)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		writeTaggedFLAC(t, path, map[string]string{
			"title":  "Song " + f.track,
			"artist": f.artist,
			"album":  "VA Compilation",
			"date":   "2021",
			"track":  f.track,
		})
		if err := ProcessFile(ctx, path, queries, coverDir); err != nil {
			t.Fatalf("re-ingest ProcessFile %s: %v", f.name, err)
		}
	}

	albums, err := queries.ListAlbumsAlphabetical(ctx, sqlc.ListAlbumsAlphabeticalParams{Limit: 10})
	if err != nil {
		t.Fatalf("ListAlbumsAlphabetical: %v", err)
	}
	if len(albums) != 1 || albums[0].SongCount != 2 {
		t.Fatalf("got %d albums, want 1 album with 2 songs (year fix must not split)", len(albums))
	}
	if !albums[0].ReleaseYear.Valid || albums[0].ReleaseYear.Int32 != 2021 {
		t.Errorf("release_year = %v, want 2021", albums[0].ReleaseYear)
	}
}

func TestProcessFile_ReingestWithRepeatedArtistCredit(t *testing.T) {
	queries := testQueries(t)
	path := filepath.Join(t.TempDir(), "01.flac")
	ingestTaggedFile(t, queries, path, "Beta", "Album")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	ingestTaggedFile(t, queries, path, "Alpha feat. Alpha", "Album")

	track, err := queries.GetTrackByPath(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	artists, err := queries.ListArtistsByTrack(t.Context(), track.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(artists) != 1 || artists[0].Name != "Alpha" {
		t.Errorf("track artists = %+v, want only Alpha", artists)
	}
}

func TestProcessFile_RejectsArtistTagWithoutNames(t *testing.T) {
	queries := testQueries(t)
	path := filepath.Join(t.TempDir(), "01.flac")
	writeTaggedFLAC(t, path, map[string]string{"title": "Song", "artist": " & ", "album": "Album"})
	if err := ProcessFile(t.Context(), path, queries, t.TempDir()); err == nil {
		t.Fatal("expected an error for an artist tag with only separators")
	}
}

func TestProcessFile_SkipsVersionAlreadyIngested(t *testing.T) {
	queries := testQueries(t)
	pool := testPool(t)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "01.flac")
	ingestTaggedFile(t, queries, path, "Artist", "Album")

	// A re-ingest would overwrite this marker with the file's real title.
	const marker = "not re-ingested"
	if _, err := pool.Exec(ctx, "UPDATE tracks SET title = $1", marker); err != nil {
		t.Fatal(err)
	}
	title := func() string {
		t.Helper()
		if err := ProcessFile(ctx, path, queries, t.TempDir()); err != nil {
			t.Fatalf("ProcessFile: %v", err)
		}
		track, err := queries.GetTrackByPath(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		return track.Title
	}

	if got := title(); got != marker {
		t.Errorf("title = %q, want %q: unchanged file was ingested again", got, marker)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	newer := info.ModTime().Add(time.Second)
	if err := os.Chtimes(path, newer, newer); err != nil {
		t.Fatal(err)
	}
	if got := title(); got == marker {
		t.Error("file with a new mtime was not ingested again")
	}
}

func TestProcessFile_RetryRemovesAlbumEmptiedByInterruptedMove(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "01.flac")
	ingestTaggedFile(t, queries, path, "Artist", "New Album")

	// State left by an attempt that moved the track and then stopped: the old
	// album is empty and the track carries the incomplete marker.
	artist, err := queries.GetArtistByName(ctx, "Artist")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := queries.CreateAlbum(ctx, sqlc.CreateAlbumParams{Title: "Old Album", ArtistID: artist.ID}); err != nil {
		t.Fatal(err)
	}
	if err := queries.SetTrackFileModTime(ctx, sqlc.SetTrackFileModTimeParams{
		Path:        path,
		FileModTime: pgtype.Int8{Int64: incompleteModTime, Valid: true},
	}); err != nil {
		t.Fatal(err)
	}

	if err := ProcessFile(ctx, path, queries, t.TempDir()); err != nil {
		t.Fatalf("ProcessFile: %v", err)
	}
	if got := albumCount(t, queries); got != 1 {
		t.Errorf("got %d albums, want 1", got)
	}
}

func TestGetTrackByFingerprint_ExcludesTheFileItself(t *testing.T) {
	queries := testQueries(t)
	pool := testPool(t)
	ctx := t.Context()
	dir := t.TempDir()
	first, second := filepath.Join(dir, "01.flac"), filepath.Join(dir, "02.flac")

	ingestTaggedFile(t, queries, first, "Artist", "Album")
	if _, err := pool.Exec(ctx, "UPDATE tracks SET fingerprint = 'same-audio'"); err != nil {
		t.Fatal(err)
	}
	if got, err := queries.GetTrackByFingerprint(ctx, sqlc.GetTrackByFingerprintParams{Fingerprint: "same-audio", ExcludePath: first}); err == nil {
		t.Errorf("file reported as a duplicate of itself: %s", got.Path)
	}
	got, err := queries.GetTrackByFingerprint(ctx, sqlc.GetTrackByFingerprintParams{Fingerprint: "same-audio", ExcludePath: second})
	if err != nil || got.Path != first {
		t.Errorf("duplicate lookup = %q, %v; want %q", got.Path, err, first)
	}
}

func rewriteTaggedFLAC(t *testing.T, path string, tags map[string]string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeTaggedFLAC(t, path, tags)
}

func TestProcessFile_RefreshAlbumArtistAfterTrackMove_NoAlbumArtistTag(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	dir := t.TempDir()
	coverDir := t.TempDir()

	p1 := filepath.Join(dir, "01.flac")
	p2 := filepath.Join(dir, "02.flac")
	writeTaggedFLAC(t, p1, map[string]string{"title": "One", "artist": "Alpha", "album": "Mix", "track": "1"})
	writeTaggedFLAC(t, p2, map[string]string{"title": "Two", "artist": "Beta", "album": "Mix", "track": "2"})
	if err := ProcessFile(ctx, p1, queries, coverDir); err != nil {
		t.Fatalf("ProcessFile 01: %v", err)
	}
	if err := ProcessFile(ctx, p2, queries, coverDir); err != nil {
		t.Fatalf("ProcessFile 02: %v", err)
	}
	oldAlbumID := mustTrack(t, queries, p1).AlbumID

	rewriteTaggedFLAC(t, p1, map[string]string{"title": "One", "artist": "Alpha", "album": "Other", "track": "1"})
	if err := ProcessFile(ctx, p1, queries, coverDir); err != nil {
		t.Fatalf("re-ingest 01: %v", err)
	}

	album, err := queries.GetAlbum(ctx, oldAlbumID)
	if err != nil {
		t.Fatalf("GetAlbum(Mix): %v", err)
	}
	artist, err := queries.GetArtist(ctx, album.ArtistID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if artist.Name != "Beta" {
		t.Errorf("Mix album artist = %q, want %q", artist.Name, "Beta")
	}
	tracks, err := queries.ListTracksByAlbum(ctx, oldAlbumID)
	if err != nil {
		t.Fatalf("ListTracksByAlbum: %v", err)
	}
	if len(tracks) != 1 || tracks[0].Path != p2 {
		t.Errorf("Mix tracks = %+v, want only %s", tracks, p2)
	}
}

func TestProcessFile_RefreshAlbumArtistAfterTrackMove_ExplicitAlbumArtistKept(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	dir := t.TempDir()
	coverDir := t.TempDir()

	p1 := filepath.Join(dir, "01.flac")
	p2 := filepath.Join(dir, "02.flac")
	writeTaggedFLAC(t, p1, map[string]string{"title": "One", "artist": "Alpha", "album_artist": "Alpha", "album": "Mix", "track": "1"})
	writeTaggedFLAC(t, p2, map[string]string{"title": "Two", "artist": "Beta", "album_artist": "Alpha", "album": "Mix", "track": "2"})
	if err := ProcessFile(ctx, p1, queries, coverDir); err != nil {
		t.Fatalf("ProcessFile 01: %v", err)
	}
	if err := ProcessFile(ctx, p2, queries, coverDir); err != nil {
		t.Fatalf("ProcessFile 02: %v", err)
	}
	oldAlbumID := mustTrack(t, queries, p1).AlbumID

	rewriteTaggedFLAC(t, p1, map[string]string{"title": "One", "artist": "Alpha", "album_artist": "Alpha", "album": "Other", "track": "1"})
	if err := ProcessFile(ctx, p1, queries, coverDir); err != nil {
		t.Fatalf("re-ingest 01: %v", err)
	}

	album, err := queries.GetAlbum(ctx, oldAlbumID)
	if err != nil {
		t.Fatalf("GetAlbum(Mix): %v", err)
	}
	artist, err := queries.GetArtist(ctx, album.ArtistID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if artist.Name != "Alpha" {
		t.Errorf("Mix album artist = %q, want %q", artist.Name, "Alpha")
	}
}

func TestProcessFile_RefreshAlbumArtistAfterTrackMove_VariousArtistsKept(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	dir := t.TempDir()
	coverDir := t.TempDir()

	files := []struct{ name, artist, track string }{
		{"01.flac", "One", "1"},
		{"02.flac", "Two", "2"},
		{"03.flac", "Three", "3"},
	}
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		writeTaggedFLAC(t, p, map[string]string{
			"title":        "Song " + f.track,
			"artist":       f.artist,
			"album_artist": "Various Artists",
			"album":        "Comp",
			"track":        f.track,
		})
		if err := ProcessFile(ctx, p, queries, coverDir); err != nil {
			t.Fatalf("ProcessFile %s: %v", f.name, err)
		}
	}
	p1 := filepath.Join(dir, "01.flac")
	oldAlbumID := mustTrack(t, queries, p1).AlbumID

	rewriteTaggedFLAC(t, p1, map[string]string{
		"title":        "Song 1",
		"artist":       "One",
		"album_artist": "One",
		"album":        "Solo",
		"track":        "1",
	})
	if err := ProcessFile(ctx, p1, queries, coverDir); err != nil {
		t.Fatalf("re-ingest 01: %v", err)
	}

	album, err := queries.GetAlbum(ctx, oldAlbumID)
	if err != nil {
		t.Fatalf("GetAlbum(Comp): %v", err)
	}
	artist, err := queries.GetArtist(ctx, album.ArtistID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if artist.Name != "Various Artists" {
		t.Errorf("Comp album artist = %q, want %q", artist.Name, "Various Artists")
	}
}

func TestProcessFile_RefreshAlbumArtistAfterTrackMove_MissingFileLeavesArtistUnchanged(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	dir := t.TempDir()
	coverDir := t.TempDir()

	p1 := filepath.Join(dir, "01.flac")
	p2 := filepath.Join(dir, "02.flac")
	writeTaggedFLAC(t, p1, map[string]string{"title": "One", "artist": "Alpha", "album": "Mix", "track": "1"})
	writeTaggedFLAC(t, p2, map[string]string{"title": "Two", "artist": "Beta", "album": "Mix", "track": "2"})
	if err := ProcessFile(ctx, p1, queries, coverDir); err != nil {
		t.Fatalf("ProcessFile 01: %v", err)
	}
	if err := ProcessFile(ctx, p2, queries, coverDir); err != nil {
		t.Fatalf("ProcessFile 02: %v", err)
	}
	oldAlbumID := mustTrack(t, queries, p1).AlbumID

	if err := os.Remove(p2); err != nil {
		t.Fatal(err)
	}
	rewriteTaggedFLAC(t, p1, map[string]string{"title": "One", "artist": "Alpha", "album": "Other", "track": "1"})
	if err := ProcessFile(ctx, p1, queries, coverDir); err != nil {
		t.Fatalf("re-ingest 01: %v", err)
	}

	album, err := queries.GetAlbum(ctx, oldAlbumID)
	if err != nil {
		t.Fatalf("GetAlbum(Mix): %v", err)
	}
	artist, err := queries.GetArtist(ctx, album.ArtistID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if artist.Name != "Alpha" {
		t.Errorf("Mix album artist = %q, want unchanged %q", artist.Name, "Alpha")
	}
}

func mustTrack(t *testing.T, queries *sqlc.Queries, path string) sqlc.Track {
	t.Helper()
	tr, err := queries.GetTrackByPath(t.Context(), path)
	if err != nil {
		t.Fatalf("GetTrackByPath(%s): %v", path, err)
	}
	return tr
}

func TestProcessFile_RefreshAlbumArtistAfterTrackMove_RestoresCreditOfRemainingFiles(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		tags       map[string]string
	}{
		{"explicit album artist", "Various Artists", map[string]string{"artist": "Beta", "album_artist": "Various Artists"}},
		{"composite artist", "Beta & Gamma", map[string]string{"artist": "Beta & Gamma"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			queries := testQueries(t)
			ctx := t.Context()
			dir := t.TempDir()
			coverDir := t.TempDir()
			moved := filepath.Join(dir, "01.flac")
			kept := filepath.Join(dir, "02.flac")

			tc.tags["title"], tc.tags["album"], tc.tags["track"] = "Two", "Mix", "2"
			writeTaggedFLAC(t, kept, tc.tags)
			writeTaggedFLAC(t, moved, map[string]string{"title": "One", "artist": "Alpha", "album": "Mix", "track": "1"})
			for _, p := range []string{kept, moved} {
				if err := ProcessFile(ctx, p, queries, coverDir); err != nil {
					t.Fatalf("ProcessFile %s: %v", p, err)
				}
			}
			albumID := mustTrack(t, queries, kept).AlbumID
			if got := albumArtistName(t, queries, albumID); got != "Alpha" {
				t.Fatalf("album artist before the move = %q, want Alpha", got)
			}

			rewriteTaggedFLAC(t, moved, map[string]string{"title": "One", "artist": "Alpha", "album": "Other", "track": "1"})
			if err := ProcessFile(ctx, moved, queries, coverDir); err != nil {
				t.Fatalf("re-ingest: %v", err)
			}
			if got := albumArtistName(t, queries, albumID); got != tc.want {
				t.Errorf("album artist = %q, want %q", got, tc.want)
			}
		})
	}
}

func albumArtistName(t *testing.T, queries *sqlc.Queries, albumID pgtype.UUID) string {
	t.Helper()
	album, err := queries.GetAlbum(t.Context(), albumID)
	if err != nil {
		t.Fatalf("GetAlbum: %v", err)
	}
	artist, err := queries.GetArtist(t.Context(), album.ArtistID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	return artist.Name
}

func TestProcessFile_AlbumArtistFixJoinsRemainingFilesInOneAlbum(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	dir := t.TempDir()
	coverDir := t.TempDir()
	kept := filepath.Join(dir, "02.flac")
	fixed := filepath.Join(dir, "01.flac")

	writeTaggedFLAC(t, kept, map[string]string{"title": "Two", "artist": "Beta", "album_artist": "Various Artists", "album": "Mix", "track": "2"})
	writeTaggedFLAC(t, fixed, map[string]string{"title": "One", "artist": "Alpha", "album": "Mix", "track": "1"})
	for _, p := range []string{kept, fixed} {
		if err := ProcessFile(ctx, p, queries, coverDir); err != nil {
			t.Fatalf("ProcessFile %s: %v", p, err)
		}
	}

	rewriteTaggedFLAC(t, fixed, map[string]string{"title": "One", "artist": "Alpha", "album_artist": "Various Artists", "album": "Mix", "track": "1"})
	if err := ProcessFile(ctx, fixed, queries, coverDir); err != nil {
		t.Fatalf("re-ingest: %v", err)
	}

	albumID := mustTrack(t, queries, fixed).AlbumID
	if got := mustTrack(t, queries, kept).AlbumID; got != albumID {
		t.Errorf("tracks are in different albums: %s and %s", got, albumID)
	}
	if got := albumCount(t, queries); got != 1 {
		t.Errorf("got %d albums, want 1", got)
	}
	if got := albumArtistName(t, queries, albumID); got != "Various Artists" {
		t.Errorf("album artist = %q, want Various Artists", got)
	}
}

func TestProcessFile_AlbumArtistFixMatchingMostFrequentArtistDoesNotDuplicateAlbum(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	dir := t.TempDir()
	coverDir := t.TempDir()
	var paths []string
	for i, artist := range []string{"Alpha", "Beta", "Gamma"} {
		n := strconv.Itoa(i + 1)
		p := filepath.Join(dir, n+".flac")
		writeTaggedFLAC(t, p, map[string]string{"title": "Song " + n, "artist": artist, "album": "Mix", "track": n})
		if err := ProcessFile(ctx, p, queries, coverDir); err != nil {
			t.Fatalf("ProcessFile %s: %v", p, err)
		}
		paths = append(paths, p)
	}

	rewriteTaggedFLAC(t, paths[0], map[string]string{"title": "Song 1", "artist": "Alpha", "album_artist": "Beta", "album": "Mix", "track": "1"})
	if err := ProcessFile(ctx, paths[0], queries, coverDir); err != nil {
		t.Fatalf("re-ingest: %v", err)
	}

	albumID := mustTrack(t, queries, paths[0]).AlbumID
	for _, p := range paths[1:] {
		if got := mustTrack(t, queries, p).AlbumID; got != albumID {
			t.Errorf("%s is in album %s, want %s", p, got, albumID)
		}
	}
	if got := albumCount(t, queries); got != 1 {
		t.Errorf("got %d albums, want 1", got)
	}
	if got := albumArtistName(t, queries, albumID); got != "Beta" {
		t.Errorf("album artist = %q, want Beta", got)
	}
}

func TestMoveAlbumContents_OnlyFillsMissingMetadata(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	artist, err := queries.CreateArtist(ctx, "Artist")
	if err != nil {
		t.Fatal(err)
	}
	create := func(cover string, year pgtype.Int4) pgtype.UUID {
		t.Helper()
		album, err := queries.CreateAlbum(ctx, sqlc.CreateAlbumParams{Title: "Mix", ArtistID: artist.ID, CoverArtPath: cover, ReleaseYear: year})
		if err != nil {
			t.Fatal(err)
		}
		return album.ID
	}
	source := create("/covers/source.jpg", pgtype.Int4{Int32: 2020, Valid: true})
	empty := create("", pgtype.Int4{})
	complete := create("/covers/own.jpg", pgtype.Int4{Int32: 1999, Valid: true})

	for _, tc := range []struct {
		target pgtype.UUID
		cover  string
		year   int32
	}{
		{empty, "/covers/source.jpg", 2020},
		{complete, "/covers/own.jpg", 1999},
	} {
		if err := queries.MoveAlbumContents(ctx, sqlc.MoveAlbumContentsParams{FromAlbumID: source, ToAlbumID: tc.target}); err != nil {
			t.Fatal(err)
		}
		got, err := queries.GetAlbum(ctx, tc.target)
		if err != nil {
			t.Fatal(err)
		}
		if got.CoverArtPath != tc.cover || got.ReleaseYear.Int32 != tc.year {
			t.Errorf("cover %q year %v, want %q %d", got.CoverArtPath, got.ReleaseYear, tc.cover, tc.year)
		}
	}
}

func TestProcessFile_BulkRetagDoesNotMergePendingFilesIntoUnrelatedAlbum(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	dir := t.TempDir()
	coverDir := t.TempDir()
	unrelated := filepath.Join(t.TempDir(), "01.flac")
	first := filepath.Join(dir, "01.flac")
	second := filepath.Join(dir, "02.flac")

	writeTaggedFLAC(t, unrelated, map[string]string{"title": "Else", "artist": "Beta", "album": "Mix", "track": "1"})
	writeTaggedFLAC(t, first, map[string]string{"title": "One", "artist": "Alpha", "album": "Mix", "track": "1"})
	writeTaggedFLAC(t, second, map[string]string{"title": "Two", "artist": "Gamma", "album": "Mix", "track": "2"})
	for _, p := range []string{unrelated, first, second} {
		if err := ProcessFile(ctx, p, queries, coverDir); err != nil {
			t.Fatalf("ProcessFile %s: %v", p, err)
		}
	}
	oldAlbumID := mustTrack(t, queries, second).AlbumID
	if got := mustTrack(t, queries, first).AlbumID; got != oldAlbumID {
		t.Fatalf("tracks start in different albums: %s and %s", got, oldAlbumID)
	}

	rewriteTaggedFLAC(t, first, map[string]string{"title": "One", "artist": "Beta", "album": "Other", "track": "1"})
	rewriteTaggedFLAC(t, second, map[string]string{"title": "Two", "artist": "Beta", "album": "Other", "track": "2"})
	if err := ProcessFile(ctx, first, queries, coverDir); err != nil {
		t.Fatalf("re-ingest first: %v", err)
	}
	if got := mustTrack(t, queries, second).AlbumID; got != oldAlbumID {
		t.Errorf("pending track moved to album %s, want it left in %s", got, oldAlbumID)
	}

	if err := ProcessFile(ctx, second, queries, coverDir); err != nil {
		t.Fatalf("re-ingest second: %v", err)
	}
	if a, b := mustTrack(t, queries, first).AlbumID, mustTrack(t, queries, second).AlbumID; a != b {
		t.Errorf("retagged tracks are in different albums: %s and %s", a, b)
	}
	if got := albumCount(t, queries); got != 2 {
		t.Errorf("got %d albums, want 2 (Mix by Beta and Other)", got)
	}
}

func TestProcessFile_SameTitleRetagDoesNotMergePendingFilesIntoUnrelatedAlbum(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()
	dir := t.TempDir()
	coverDir := t.TempDir()
	unrelated := filepath.Join(t.TempDir(), "01.flac")
	files := []struct{ path, artist, newArtist, newAlbum string }{
		{filepath.Join(dir, "01.flac"), "Alpha", "Alpha", "Other"},
		{filepath.Join(dir, "02.flac"), "Beta", "Delta", "Mix"},
		{filepath.Join(dir, "03.flac"), "Gamma", "Echo", "Mix"},
	}
	for i, f := range files {
		n := strconv.Itoa(i + 1)
		writeTaggedFLAC(t, f.path, map[string]string{"title": "Song " + n, "artist": f.artist, "album": "Mix", "track": n})
		if err := ProcessFile(ctx, f.path, queries, coverDir); err != nil {
			t.Fatalf("ProcessFile %s: %v", f.path, err)
		}
	}
	writeTaggedFLAC(t, unrelated, map[string]string{"title": "Else", "artist": "Beta", "album": "Mix", "track": "1"})
	if err := ProcessFile(ctx, unrelated, queries, coverDir); err != nil {
		t.Fatalf("ProcessFile unrelated: %v", err)
	}
	oldAlbumID := mustTrack(t, queries, files[0].path).AlbumID

	for i, f := range files {
		n := strconv.Itoa(i + 1)
		rewriteTaggedFLAC(t, f.path, map[string]string{"title": "Song " + n, "artist": f.newArtist, "album": f.newAlbum, "track": n})
	}
	for _, f := range files {
		if err := ProcessFile(ctx, f.path, queries, coverDir); err != nil {
			t.Fatalf("re-ingest %s: %v", f.path, err)
		}
		for _, rest := range files[1:] {
			if got := mustTrack(t, queries, rest.path).AlbumID; got != oldAlbumID {
				t.Fatalf("after re-ingesting %s, %s is in album %s, want %s", f.path, rest.path, got, oldAlbumID)
			}
		}
	}
	if got := albumArtistName(t, queries, oldAlbumID); got != "Delta" {
		t.Errorf("album artist = %q, want Delta", got)
	}
}
