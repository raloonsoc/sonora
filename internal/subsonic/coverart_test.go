package subsonic

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type stubRow struct {
	err error
}

func (r stubRow) Scan(...any) error { return r.err }

// stubDB feeds sqlc.Queries one canned row per QueryRow call, so DB failures
// can be simulated without Postgres.
type stubDB struct {
	rows []pgx.Row
}

func (d *stubDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (d *stubDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, nil
}

func (d *stubDB) QueryRow(context.Context, string, ...any) pgx.Row {
	row := d.rows[0]
	d.rows = d.rows[1:]
	return row
}

func TestGetCoverArtHandler_ServesFile(t *testing.T) {
	queries := testQueries(t)
	artist, err := queries.CreateArtist(t.Context(), "Test Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}

	coverPath := t.TempDir() + "/cover.jpg"
	if err := os.WriteFile(coverPath, []byte("fake jpeg bytes"), 0o644); err != nil {
		t.Fatalf("writing cover file: %v", err)
	}
	album, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{
		Title: "Test Album", ArtistID: artist.ID, CoverArtPath: coverPath,
	})
	if err != nil {
		t.Fatalf("creating album: %v", err)
	}

	h := &Handler{Queries: queries}
	req := httptest.NewRequest(http.MethodGet, "/rest/getCoverArt?id="+album.ID.String(), nil)
	rec := httptest.NewRecorder()
	h.GetCoverArtHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "fake jpeg bytes" {
		t.Errorf("body = %q, want %q", rec.Body.String(), "fake jpeg bytes")
	}
}

func TestGetCoverArtHandler_NoCoverArtPath(t *testing.T) {
	queries := testQueries(t)
	artist, err := queries.CreateArtist(t.Context(), "Test Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	album, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{Title: "Test Album", ArtistID: artist.ID})
	if err != nil {
		t.Fatalf("creating album: %v", err)
	}

	h := &Handler{Queries: queries}
	req := httptest.NewRequest(http.MethodGet, "/rest/getCoverArt?id="+album.ID.String(), nil)
	rec := httptest.NewRecorder()
	h.GetCoverArtHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestGetCoverArtHandler_FileMissingOnDisk(t *testing.T) {
	queries := testQueries(t)
	artist, err := queries.CreateArtist(t.Context(), "Test Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	album, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{
		Title: "Test Album", ArtistID: artist.ID, CoverArtPath: "/nonexistent/path/cover.jpg",
	})
	if err != nil {
		t.Fatalf("creating album: %v", err)
	}

	h := &Handler{Queries: queries}
	req := httptest.NewRequest(http.MethodGet, "/rest/getCoverArt?id="+album.ID.String(), nil)
	rec := httptest.NewRecorder()
	h.GetCoverArtHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestGetCoverArtHandler_MissingID(t *testing.T) {
	queries := testQueries(t)
	h := &Handler{Queries: queries}

	req := httptest.NewRequest(http.MethodGet, "/rest/getCoverArt", nil)
	rec := httptest.NewRecorder()
	h.GetCoverArtHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

// An id that isn't an album falls through to artist lookup — artist
// photos are a remote Deezer URL, not a local file, so they're served via
// redirect rather than os.Open.
func TestGetCoverArtHandler_RedirectsForArtistImage(t *testing.T) {
	queries := testQueries(t)
	artist, err := queries.CreateArtist(t.Context(), "Test Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	if err := queries.UpdateArtistImageURL(t.Context(), sqlc.UpdateArtistImageURLParams{
		ID: artist.ID, ImageUrl: "https://example.com/artist.jpg",
	}); err != nil {
		t.Fatalf("seeding artist image: %v", err)
	}

	h := &Handler{Queries: queries}
	req := httptest.NewRequest(http.MethodGet, "/rest/getCoverArt?id="+artist.ID.String(), nil)
	rec := httptest.NewRecorder()
	h.GetCoverArtHandler(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if got := rec.Header().Get("Location"); got != "https://example.com/artist.jpg" {
		t.Errorf("Location = %q, want %q", got, "https://example.com/artist.jpg")
	}
}

func TestGetCoverArtHandler_ArtistWithNoImage(t *testing.T) {
	queries := testQueries(t)
	artist, err := queries.CreateArtist(t.Context(), "Test Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}

	h := &Handler{Queries: queries}
	req := httptest.NewRequest(http.MethodGet, "/rest/getCoverArt?id="+artist.ID.String(), nil)
	rec := httptest.NewRecorder()
	h.GetCoverArtHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestGetCoverArtHandler_NeitherAlbumNorArtist(t *testing.T) {
	queries := testQueries(t)
	h := &Handler{Queries: queries}

	req := httptest.NewRequest(http.MethodGet, "/rest/getCoverArt?id=00000000-0000-0000-0000-000000000000", nil)
	rec := httptest.NewRecorder()
	h.GetCoverArtHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestGetCoverArtHandler_AlbumLookupErrorIsNotAnArtist(t *testing.T) {
	h := &Handler{Queries: sqlc.New(&stubDB{rows: []pgx.Row{
		stubRow{err: errors.New("connection refused")},
	}})}

	req := httptest.NewRequest(http.MethodGet, "/rest/getCoverArt?id=11111111-1111-1111-1111-111111111111", nil)
	rec := httptest.NewRecorder()
	h.GetCoverArtHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeGeneric)
}

func TestGetCoverArtHandler_ArtistLookupErrorIsNotNotFound(t *testing.T) {
	h := &Handler{Queries: sqlc.New(&stubDB{rows: []pgx.Row{
		stubRow{err: pgx.ErrNoRows},
		stubRow{err: errors.New("connection refused")},
	}})}

	req := httptest.NewRequest(http.MethodGet, "/rest/getCoverArt?id=11111111-1111-1111-1111-111111111111", nil)
	rec := httptest.NewRecorder()
	h.GetCoverArtHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeGeneric)
}

func TestImageHandler_ServesSignedCover(t *testing.T) {
	queries := testQueries(t)
	artist, err := queries.CreateArtist(t.Context(), "Test Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	coverPath := t.TempDir() + "/cover.jpg"
	if err := os.WriteFile(coverPath, []byte("signed image bytes"), 0o644); err != nil {
		t.Fatalf("writing cover file: %v", err)
	}
	album, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{
		Title: "Test Album", ArtistID: artist.ID, CoverArtPath: coverPath,
	})
	if err != nil {
		t.Fatalf("creating album: %v", err)
	}

	h := &Handler{Queries: queries, JWTSecret: "test-secret"}
	req := httptest.NewRequest(http.MethodGet, "/img/"+album.ID.String(), nil)
	req.SetPathValue("id", album.ID.String())
	req.URL.RawQuery = "sig=" + h.imageSignature(album.ID.String())
	rec := httptest.NewRecorder()
	h.ImageHandler(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "signed image bytes" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestImageHandler_RejectsInvalidSignature(t *testing.T) {
	for _, target := range []string{
		"/img/11111111-1111-1111-1111-111111111111",
		"/img/11111111-1111-1111-1111-111111111111?sig=wrong",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.SetPathValue("id", "11111111-1111-1111-1111-111111111111")
		rec := httptest.NewRecorder()
		(&Handler{}).ImageHandler(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", target, rec.Code)
		}
	}
}
