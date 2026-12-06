package share

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/streaming"
)

func testQueries(t *testing.T) *sqlc.Queries {
	t.Helper()

	dbURL := os.Getenv("SONORA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("SONORA_TEST_DATABASE_URL not set, skipping test that needs postgres")
	}

	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(context.Background(), "TRUNCATE users, artists, albums, tracks, playlists, playlist_tracks, starred_items, shares, share_entries CASCADE"); err != nil {
		t.Fatalf("truncating tables: %v", err)
	}
	return sqlc.New(pool)
}

type shareFixture struct {
	share sqlc.Share
	track sqlc.Track
	audio []byte
	mux   *http.ServeMux
}

// seedShare creates a share containing one entry of itemType pointing at the
// seeded track's album, playlist or the track itself.
func seedShare(t *testing.T, queries *sqlc.Queries, itemType string, expires *time.Time, description string) shareFixture {
	t.Helper()
	ctx := context.Background()

	user, err := queries.CreateUser(ctx, sqlc.CreateUserParams{
		Username:                  "alice",
		PasswordEncrypted:         []byte("unused"),
		PasswordSubsonicEncrypted: []byte("unused"),
	})
	if err != nil {
		t.Fatalf("creating user: %v", err)
	}
	artist, err := queries.CreateArtist(ctx, "Artist Name")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	album, err := queries.CreateAlbum(ctx, sqlc.CreateAlbumParams{Title: "Album Title", ArtistID: artist.ID})
	if err != nil {
		t.Fatalf("creating album: %v", err)
	}

	audio := []byte("original-audio-bytes")
	path := filepath.Join(t.TempDir(), "track.flac")
	if err := os.WriteFile(path, audio, 0o600); err != nil {
		t.Fatalf("writing audio file: %v", err)
	}
	track, err := queries.CreateTrack(ctx, sqlc.CreateTrackParams{
		Title:           "Shared Song",
		AlbumID:         album.ID,
		ArtistID:        artist.ID,
		DurationSeconds: 187,
		Path:            path,
		Format:          "flac",
		SampleRate:      44100,
	})
	if err != nil {
		t.Fatalf("creating track: %v", err)
	}

	expiresAt := pgtype.Timestamptz{}
	if expires != nil {
		expiresAt = pgtype.Timestamptz{Time: *expires, Valid: true}
	}
	share, err := queries.CreateShare(ctx, sqlc.CreateShareParams{
		UserID:      user.ID,
		Description: description,
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		t.Fatalf("creating share: %v", err)
	}

	itemID := track.ID
	if itemType == "album" {
		itemID = album.ID
	}
	if itemType == "playlist" {
		playlist, err := queries.CreatePlaylist(ctx, sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: user.ID})
		if err != nil {
			t.Fatalf("creating playlist: %v", err)
		}
		if _, err := queries.AddPlaylistTrack(ctx, sqlc.AddPlaylistTrackParams{
			PlaylistID: playlist.ID,
			TrackID:    track.ID,
			Position:   0,
		}); err != nil {
			t.Fatalf("adding playlist track: %v", err)
		}
		itemID = playlist.ID
	}
	if err := queries.AddShareEntry(ctx, sqlc.AddShareEntryParams{
		ShareID:  share.ID,
		Position: 0,
		ItemType: itemType,
		ItemID:   itemID,
	}); err != nil {
		t.Fatalf("adding share entry: %v", err)
	}

	streams := &streaming.Handler{Queries: queries}
	handler := &Handler{Queries: queries, Streams: streams}
	mux := http.NewServeMux()
	handler.Register(mux)

	return shareFixture{share: share, track: track, audio: audio, mux: mux}
}

func TestPageHandler_RendersTracksAndEscapesDescription(t *testing.T) {
	queries := testQueries(t)
	fixture := seedShare(t, queries, "album", nil, `<script>alert("x")</script> & more`)

	req := httptest.NewRequest(http.MethodGet, "/share/"+fixture.share.ID.String(), nil)
	rec := httptest.NewRecorder()
	fixture.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if contentType := rec.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", contentType)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "Shared Song") {
		t.Error("page does not list the shared track")
	}
	if !strings.Contains(body, `src="/share/`+fixture.share.ID.String()+`/stream/`+fixture.track.ID.String()+`"`) {
		t.Error("page does not point the audio element at the share stream")
	}
	if strings.Contains(body, "<script>alert") {
		t.Error("share description was not HTML-escaped")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Error("expected escaped description in the page")
	}
	if !strings.Contains(body, "Artist Name") || !strings.Contains(body, "Album Title") {
		t.Error("page does not show artist and album names")
	}

	stored, err := queries.GetShare(t.Context(), fixture.share.ID)
	if err != nil {
		t.Fatalf("loading share: %v", err)
	}
	if stored.VisitCount != 1 {
		t.Errorf("visitCount = %d, want 1", stored.VisitCount)
	}
	if !stored.LastVisitedAt.Valid {
		t.Error("lastVisitedAt was not recorded")
	}
}

func TestPageHandler_UnknownShareReturns404(t *testing.T) {
	queries := testQueries(t)
	fixture := seedShare(t, queries, "track", nil, "")

	req := httptest.NewRequest(http.MethodGet, "/share/00000000-0000-0000-0000-000000000001", nil)
	rec := httptest.NewRecorder()
	fixture.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Share not found") {
		t.Errorf("body = %q, want the 404 page", rec.Body.String())
	}
}

func TestPageHandler_InvalidIDReturns404(t *testing.T) {
	queries := testQueries(t)
	fixture := seedShare(t, queries, "track", nil, "")

	req := httptest.NewRequest(http.MethodGet, "/share/not-a-uuid", nil)
	rec := httptest.NewRecorder()
	fixture.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestPageHandler_ExpiredShareReturns404(t *testing.T) {
	queries := testQueries(t)
	past := time.Now().Add(-time.Hour)
	fixture := seedShare(t, queries, "track", &past, "")

	req := httptest.NewRequest(http.MethodGet, "/share/"+fixture.share.ID.String(), nil)
	rec := httptest.NewRecorder()
	fixture.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}

	stored, err := queries.GetShare(t.Context(), fixture.share.ID)
	if err != nil {
		t.Fatalf("loading share: %v", err)
	}
	if stored.VisitCount != 0 {
		t.Errorf("visitCount = %d, want 0 for an expired share", stored.VisitCount)
	}
}

func TestStreamHandler_ServesOriginalFile(t *testing.T) {
	queries := testQueries(t)
	fixture := seedShare(t, queries, "album", nil, "")

	req := httptest.NewRequest(http.MethodGet, "/share/"+fixture.share.ID.String()+"/stream/"+fixture.track.ID.String(), nil)
	rec := httptest.NewRecorder()
	fixture.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "audio/flac" {
		t.Errorf("Content-Type = %q, want audio/flac", got)
	}
	if rec.Body.String() != string(fixture.audio) {
		t.Errorf("body = %q, want the original file bytes", rec.Body.String())
	}
}

func TestStreamHandler_PlaylistMembership(t *testing.T) {
	queries := testQueries(t)
	fixture := seedShare(t, queries, "playlist", nil, "")

	req := httptest.NewRequest(http.MethodGet, "/share/"+fixture.share.ID.String()+"/stream/"+fixture.track.ID.String(), nil)
	rec := httptest.NewRecorder()
	fixture.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestStreamHandler_RejectsTrackOutsideShare(t *testing.T) {
	queries := testQueries(t)
	fixture := seedShare(t, queries, "track", nil, "")

	other := filepath.Join(t.TempDir(), "other.flac")
	if err := os.WriteFile(other, []byte("other"), 0o600); err != nil {
		t.Fatalf("writing audio file: %v", err)
	}
	artist, err := queries.CreateArtist(t.Context(), "Other Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	album, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{Title: "Other Album", ArtistID: artist.ID})
	if err != nil {
		t.Fatalf("creating album: %v", err)
	}
	otherTrack, err := queries.CreateTrack(t.Context(), sqlc.CreateTrackParams{
		Title:    "Other Song",
		AlbumID:  album.ID,
		ArtistID: artist.ID,
		Path:     other,
		Format:   "flac",
	})
	if err != nil {
		t.Fatalf("creating track: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/share/"+fixture.share.ID.String()+"/stream/"+otherTrack.ID.String(), nil)
	rec := httptest.NewRecorder()
	fixture.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for a track outside the share", rec.Code)
	}
}

func TestStreamHandler_ExpiredShareReturns404(t *testing.T) {
	queries := testQueries(t)
	past := time.Now().Add(-time.Hour)
	fixture := seedShare(t, queries, "track", &past, "")

	req := httptest.NewRequest(http.MethodGet, "/share/"+fixture.share.ID.String()+"/stream/"+fixture.track.ID.String(), nil)
	rec := httptest.NewRecorder()
	fixture.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for an expired share", rec.Code)
	}
}
