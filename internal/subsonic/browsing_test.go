package subsonic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type countingDB struct {
	artistID   pgtype.UUID
	queryCalls int
}

func (d *countingDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (d *countingDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	d.queryCalls++
	if d.queryCalls == 1 {
		return &singleArtistRows{id: d.artistID}, nil
	}
	return &emptyRows{}, nil
}

func (d *countingDB) QueryRow(context.Context, string, ...any) pgx.Row {
	return stubRow{}
}

type singleArtistRows struct {
	pgx.Rows
	id       pgtype.UUID
	returned bool
}

func (r *singleArtistRows) Close()     {}
func (r *singleArtistRows) Err() error { return nil }

func (r *singleArtistRows) Next() bool {
	if r.returned {
		return false
	}
	r.returned = true
	return true
}

func (r *singleArtistRows) Scan(dest ...any) error {
	for _, d := range dest {
		switch p := d.(type) {
		case *pgtype.UUID:
			*p = r.id
		case *string:
			*p = "Artist"
		}
	}
	return nil
}

type emptyRows struct{ pgx.Rows }

func (emptyRows) Close()     {}
func (emptyRows) Err() error { return nil }
func (emptyRows) Next() bool { return false }

// seedNamedArtist creates an artist with its own track, linked via
// track_artists — see seedArtistAlbumTrack's doc comment for why the link
// is required for the artist to be visible to ListArtists at all.
func seedNamedArtist(t *testing.T, queries *sqlc.Queries, name string) sqlc.Artist {
	t.Helper()
	ctx := t.Context()

	artist, err := queries.CreateArtist(ctx, name)
	if err != nil {
		t.Fatalf("creating artist %q: %v", name, err)
	}
	album, err := queries.CreateAlbum(ctx, sqlc.CreateAlbumParams{Title: name + " Album", ArtistID: artist.ID})
	if err != nil {
		t.Fatalf("creating album for %q: %v", name, err)
	}
	track, err := queries.CreateTrack(ctx, sqlc.CreateTrackParams{
		Title: name + " Track", AlbumID: album.ID, ArtistID: artist.ID,
		DurationSeconds: 180, Path: "/music/" + name + ".flac", Format: "flac",
	})
	if err != nil {
		t.Fatalf("creating track for %q: %v", name, err)
	}
	if err := queries.CreateTrackArtist(ctx, sqlc.CreateTrackArtistParams{
		TrackID: track.ID, ArtistID: artist.ID, Position: 0,
	}); err != nil {
		t.Fatalf("linking track_artists for %q: %v", name, err)
	}
	return artist
}

func TestGetArtistsHandler_GroupsByFirstLetterAndSorts(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	for _, name := range []string{"Zebra", "Apple", "Zeppelin", "apple sauce"} {
		seedNamedArtist(t, queries, name)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getArtists?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetArtistsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Artists struct {
				IgnoredArticles string `json:"ignoredArticles"`
				Index           []struct {
					Name   string `json:"name"`
					Artist []struct {
						Name string `json:"name"`
					} `json:"artist"`
				} `json:"index"`
			} `json:"artists"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}

	if got := payload.SubsonicResponse.Artists.IgnoredArticles; got != ignoredArticles {
		t.Errorf("ignoredArticles = %q, want %q", got, ignoredArticles)
	}
	index := payload.SubsonicResponse.Artists.Index
	if len(index) != 2 {
		t.Fatalf("got %d letter groups, want 2 (A, Z): %+v", len(index), index)
	}
	// Letters must come out sorted: A before Z.
	if index[0].Name != "A" || index[1].Name != "Z" {
		t.Errorf("letter groups = [%s, %s], want [A, Z]", index[0].Name, index[1].Name)
	}
	if len(index[0].Artist) != 2 {
		t.Errorf("group %q has %d artists, want 2 (Apple, apple sauce)", index[0].Name, len(index[0].Artist))
	}
	if len(index[1].Artist) != 2 {
		t.Errorf("group %q has %d artists, want 2 (Zebra, Zeppelin)", index[1].Name, len(index[1].Artist))
	}
}

func TestGetArtistsHandler_IndexesByFirstRuneWithFallback(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedNamedArtist(t, queries, "")
	seedNamedArtist(t, queries, "Ñandú")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getArtists?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetArtistsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Artists struct {
				Index []struct {
					Name   string `json:"name"`
					Artist []any  `json:"artist"`
				} `json:"index"`
			} `json:"artists"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}

	groups := make(map[string]int, len(payload.SubsonicResponse.Artists.Index))
	for _, idx := range payload.SubsonicResponse.Artists.Index {
		groups[idx.Name] = len(idx.Artist)
	}
	if groups["#"] != 1 {
		t.Errorf(`empty name bucket has %d artists, want 1 in "#": %+v`, groups["#"], groups)
	}
	if groups["Ñ"] != 1 {
		t.Errorf(`"Ñandú" bucket has %d artists, want 1 in "Ñ": %+v`, groups["Ñ"], groups)
	}
}

func TestGetArtistsHandler_Empty(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getArtists?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetArtistsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Artists struct {
				Index []any `json:"index"`
			} `json:"artists"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if len(payload.SubsonicResponse.Artists.Index) != 0 {
		t.Errorf("got %d letter groups for an empty library, want 0", len(payload.SubsonicResponse.Artists.Index))
	}
}

// Starred, rating and album-count lookups must each be one bulk query instead
// of a per-artist round trip (N+1). All use Query, like the artist list itself.
func TestGetArtistsHandler_LoadsStarredArtistsInOneQuery(t *testing.T) {
	var artistID pgtype.UUID
	if err := artistID.Scan("11111111-1111-1111-1111-111111111111"); err != nil {
		t.Fatalf("building test id: %v", err)
	}
	db := &countingDB{artistID: artistID}
	h := &Handler{Queries: sqlc.New(db)}

	req := withContextUser(
		httptest.NewRequest(http.MethodGet, "/rest/getArtists?u=alice&f=json", nil),
		sqlc.User{ID: artistID},
	)
	rec := httptest.NewRecorder()
	h.GetArtistsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if db.queryCalls != 4 {
		t.Errorf("getArtists issued %d list/state queries, want 4 (artists + bulk starred + bulk ratings + bulk album counts)", db.queryCalls)
	}
}

func TestGetAlbumHandler_ReturnsAlbumWithSongsAndStarredState(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track One")

	if err := queries.StarItem(t.Context(), starItemParams(user.ID, "album", track.AlbumID)); err != nil {
		t.Fatalf("starring album: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getAlbum?u=alice&id="+track.AlbumID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetAlbumHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Album struct {
				ID        string           `json:"id"`
				SongCount int              `json:"songCount"`
				Starred   string           `json:"starred"`
				Song      []map[string]any `json:"song"`
			} `json:"album"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}

	album := payload.SubsonicResponse.Album
	if album.ID != track.AlbumID.String() {
		t.Errorf("album id = %q, want %q", album.ID, track.AlbumID.String())
	}
	if album.SongCount != 1 {
		t.Errorf("songCount = %d, want 1", album.SongCount)
	}
	if album.Starred == "" {
		t.Error(`starred album is missing its "starred" timestamp`)
	}
	if len(album.Song) != 1 || album.Song[0]["id"] != track.ID.String() {
		t.Errorf("song list = %+v, want exactly track %s", album.Song, track.ID.String())
	}
	// Song metadata must report the same MIME type the stream handler serves,
	// independent of the host's MIME database.
	if got := album.Song[0]["contentType"]; got != "audio/flac" {
		t.Errorf("song contentType = %v, want %q", got, "audio/flac")
	}
	// The track itself was never starred, only its album — the per-song
	// "starred" field must not leak the album's starred state onto it.
	if _, present := album.Song[0]["starred"]; present {
		t.Error(`unstarred track inside a starred album must not carry a "starred" field`)
	}
}

func TestGetAlbumHandler_NotFound(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getAlbum?u=alice&id=00000000-0000-0000-0000-000000000000")
	rec := httptest.NewRecorder()
	h.GetAlbumHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestGetAlbumHandler_MissingID(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getAlbum?u=alice")
	rec := httptest.NewRecorder()
	h.GetAlbumHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestGetArtistsHandler_ExposesCoverArtAndImageURL(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist := seedNamedArtist(t, queries, "Photographed Artist")
	if err := queries.UpdateArtistImageURL(t.Context(), sqlc.UpdateArtistImageURLParams{
		ID: artist.ID, ImageUrl: "https://example.com/photo.jpg",
	}); err != nil {
		t.Fatalf("seeding artist image: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getArtists?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetArtistsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Artists struct {
				Index []struct {
					Artist []map[string]any `json:"artist"`
				} `json:"index"`
			} `json:"artists"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}

	found := payload.SubsonicResponse.Artists.Index[0].Artist[0]
	if found["coverArt"] != artist.ID.String() {
		t.Errorf("coverArt = %v, want %q", found["coverArt"], artist.ID.String())
	}
	if found["artistImageUrl"] != "https://example.com/photo.jpg" {
		t.Errorf("artistImageUrl = %v, want %q", found["artistImageUrl"], "https://example.com/photo.jpg")
	}
}

// An artist with no image_url must not report a made-up artistImageUrl —
// the field should simply be absent, same convention as Starred.
func TestGetArtistsHandler_NoImageOmitsArtistImageUrl(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedNamedArtist(t, queries, "No Photo Artist")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getArtists?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetArtistsHandler(rec, req)

	var payload struct {
		SubsonicResponse struct {
			Artists struct {
				Index []struct {
					Artist []map[string]any `json:"artist"`
				} `json:"index"`
			} `json:"artists"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}

	found := payload.SubsonicResponse.Artists.Index[0].Artist[0]
	if _, present := found["artistImageUrl"]; present {
		t.Errorf("artistImageUrl = %v, want field absent for an artist with no image", found["artistImageUrl"])
	}
	if _, present := found["coverArt"]; present {
		t.Errorf("coverArt = %v, want field absent for an artist with no image", found["coverArt"])
	}
}

func TestGetArtistsHandler_MarksStarredArtists(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	artist := seedNamedArtist(t, queries, "Starred Artist")
	if err := queries.StarItem(t.Context(), starItemParams(user.ID, "artist", artist.ID)); err != nil {
		t.Fatalf("starring artist: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getArtists?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetArtistsHandler(rec, req)

	var payload struct {
		SubsonicResponse struct {
			Artists struct {
				Index []struct {
					Artist []map[string]any `json:"artist"`
				} `json:"index"`
			} `json:"artists"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}

	found := payload.SubsonicResponse.Artists.Index[0].Artist[0]
	if _, present := found["starred"]; !present {
		t.Error(`starred artist is missing its "starred" field in getArtists`)
	}
}

func TestGetArtistHandler_ExposesCoverArtImageURLAndStarred(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	artist := seedNamedArtist(t, queries, "Full Artist")
	if err := queries.UpdateArtistImageURL(t.Context(), sqlc.UpdateArtistImageURLParams{
		ID: artist.ID, ImageUrl: "https://example.com/full.jpg",
	}); err != nil {
		t.Fatalf("seeding artist image: %v", err)
	}
	if err := queries.StarItem(t.Context(), starItemParams(user.ID, "artist", artist.ID)); err != nil {
		t.Fatalf("starring artist: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getArtist?u=alice&id="+artist.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetArtistHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Artist struct {
				CoverArt       string `json:"coverArt"`
				ArtistImageUrl string `json:"artistImageUrl"`
				Starred        string `json:"starred"`
			} `json:"artist"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}

	got := payload.SubsonicResponse.Artist
	if got.CoverArt != artist.ID.String() {
		t.Errorf("coverArt = %q, want %q", got.CoverArt, artist.ID.String())
	}
	if got.ArtistImageUrl != "https://example.com/full.jpg" {
		t.Errorf("artistImageUrl = %q, want %q", got.ArtistImageUrl, "https://example.com/full.jpg")
	}
	if got.Starred == "" {
		t.Error(`starred artist is missing its "starred" timestamp in getArtist`)
	}
}

func TestGetSearchHandler_ExposesStarredState(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	artist := seedNamedArtist(t, queries, "Findme")
	ctx := t.Context()

	albums, err := queries.ListAlbumsByArtist(ctx, artist.ID)
	if err != nil || len(albums) == 0 {
		t.Fatalf("loading seeded album: %v (albums: %d)", err, len(albums))
	}
	tracks, err := queries.ListTracksByAlbum(ctx, albums[0].ID)
	if err != nil || len(tracks) == 0 {
		t.Fatalf("loading seeded track: %v (tracks: %d)", err, len(tracks))
	}

	for _, item := range []struct {
		itemType string
		id       pgtype.UUID
	}{
		{"artist", artist.ID},
		{"album", albums[0].ID},
		{"track", tracks[0].ID},
	} {
		if err := queries.StarItem(ctx, starItemParams(user.ID, item.itemType, item.id)); err != nil {
			t.Fatalf("starring %s: %v", item.itemType, err)
		}
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/search3?u=alice&query=Findme&f=json")
	rec := httptest.NewRecorder()
	h.GetSearchHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			SearchResult3 struct {
				Artist []map[string]any `json:"artist"`
				Album  []map[string]any `json:"album"`
				Song   []map[string]any `json:"song"`
			} `json:"searchResult3"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}

	result := payload.SubsonicResponse.SearchResult3
	for _, section := range []struct {
		name  string
		items []map[string]any
	}{
		{"artist", result.Artist},
		{"album", result.Album},
		{"song", result.Song},
	} {
		if len(section.items) != 1 {
			t.Fatalf("search3 returned %d %ss, want 1: %+v", len(section.items), section.name, section.items)
		}
		if _, present := section.items[0]["starred"]; !present {
			t.Errorf(`starred %s is missing its "starred" field in search3`, section.name)
		}
	}
}
