package ingest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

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
