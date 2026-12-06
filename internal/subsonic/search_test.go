package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

func TestGetSearch2Handler_ReturnsLegacyShapesWithUserState(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	artist := seedNamedArtist(t, queries, "Findme")
	albums, err := queries.ListAlbumsByArtist(t.Context(), artist.ID)
	if err != nil || len(albums) == 0 {
		t.Fatalf("loading album: %v", err)
	}
	tracks, err := queries.ListTracksByAlbum(t.Context(), albums[0].ID)
	if err != nil || len(tracks) == 0 {
		t.Fatalf("loading track: %v", err)
	}
	if err := queries.SetRating(t.Context(), sqlc.SetRatingParams{
		UserID: user.ID, ItemType: "track", ItemID: tracks[0].ID, Rating: 5,
	}); err != nil {
		t.Fatalf("rating track: %v", err)
	}
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/search2?u=alice&query=Findme&f=json")
	rec := httptest.NewRecorder()
	h.GetSearch2Handler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			SearchResult2 struct {
				Artist []map[string]any `json:"artist"`
				Album  []map[string]any `json:"album"`
				Song   []map[string]any `json:"song"`
			} `json:"searchResult2"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding search2: %v\nbody: %s", err, rec.Body.String())
	}

	result := payload.SubsonicResponse.SearchResult2
	if len(result.Artist) != 1 || len(result.Album) != 1 || len(result.Song) != 1 {
		t.Fatalf("search2 sections = %d/%d/%d, want 1/1/1",
			len(result.Artist), len(result.Album), len(result.Song))
	}
	album := result.Album[0]
	if album["isDir"] != true || album["parent"] != artist.ID.String() ||
		album["title"] != "Findme Album" {
		t.Errorf("search2 album child = %+v", album)
	}
	song := result.Song[0]
	if song["userRating"] != float64(5) {
		t.Errorf("song userRating = %v, want 5", song["userRating"])
	}
	if song["album"] != "Findme Album" || song["artist"] != "Findme" {
		t.Errorf("song context = album %v, artist %v", song["album"], song["artist"])
	}
}

type search3Result struct {
	Artist []map[string]any `json:"artist"`
	Album  []map[string]any `json:"album"`
	Song   []map[string]any `json:"song"`
}

func runSearch3(t *testing.T, h *Handler, queries *sqlc.Queries, target string) search3Result {
	t.Helper()

	req := handlerRequest(t, queries, http.MethodGet, target)
	rec := httptest.NewRecorder()
	h.GetSearchHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			SearchResult3 search3Result `json:"searchResult3"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding search3: %v\nbody: %s", err, rec.Body.String())
	}
	return payload.SubsonicResponse.SearchResult3
}

func entryNames(items []map[string]any, key string) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item[key].(string))
	}
	return names
}

// Feishin's library tabs call search3 with an empty query to page through the
// whole library; OpenSubsonic requires returning all items in that case.
func TestGetSearchHandler_EmptyQueryListsWholeLibraryWithPaging(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	for _, name := range []string{"Alpha", "Bravo", "Charlie"} {
		seedNamedArtist(t, queries, name)
	}
	h := &Handler{Queries: queries}

	firstPage := runSearch3(t, h, queries,
		`/rest/search3?u=alice&query=&artistCount=2&albumCount=2&songCount=2&f=json`)
	if got := entryNames(firstPage.Artist, "name"); !slices.Equal(got, []string{"Alpha", "Bravo"}) {
		t.Errorf("first page artists = %v, want [Alpha Bravo]", got)
	}
	if got := entryNames(firstPage.Album, "name"); !slices.Equal(got, []string{"Alpha Album", "Bravo Album"}) {
		t.Errorf("first page albums = %v", got)
	}
	if got := entryNames(firstPage.Song, "title"); !slices.Equal(got, []string{"Alpha Track", "Bravo Track"}) {
		t.Errorf("first page songs = %v", got)
	}

	secondPage := runSearch3(t, h, queries,
		`/rest/search3?u=alice&query=&artistCount=2&artistOffset=2&albumCount=2&albumOffset=2&songCount=2&songOffset=2&f=json`)
	if got := entryNames(secondPage.Artist, "name"); !slices.Equal(got, []string{"Charlie"}) {
		t.Errorf("second page artists = %v, want [Charlie]", got)
	}
	if got := entryNames(secondPage.Album, "name"); !slices.Equal(got, []string{"Charlie Album"}) {
		t.Errorf("second page albums = %v", got)
	}
	if got := entryNames(secondPage.Song, "title"); !slices.Equal(got, []string{"Charlie Track"}) {
		t.Errorf("second page songs = %v", got)
	}

	// The OpenSubsonic example sends query="" as a literal quoted value, and
	// the query parameter may be omitted entirely.
	for _, target := range []string{
		`/rest/search3?u=alice&query=%22%22&artistCount=2&f=json`,
		`/rest/search3?u=alice&artistCount=2&f=json`,
	} {
		result := runSearch3(t, h, queries, target)
		if got := entryNames(result.Artist, "name"); !slices.Equal(got, []string{"Alpha", "Bravo"}) {
			t.Errorf("%s artists = %v, want [Alpha Bravo]", target, got)
		}
	}
}

func TestGetSearch2Handler_EmptyQueryListsWholeLibrary(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	for _, name := range []string{"Alpha", "Bravo", "Charlie"} {
		seedNamedArtist(t, queries, name)
	}
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/search2?u=alice&query=&songCount=10&f=json")
	rec := httptest.NewRecorder()
	h.GetSearch2Handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			SearchResult2 struct {
				Song []map[string]any `json:"song"`
			} `json:"searchResult2"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding search2: %v\nbody: %s", err, rec.Body.String())
	}
	if got := entryNames(payload.SubsonicResponse.SearchResult2.Song, "title"); !slices.Equal(got,
		[]string{"Alpha Track", "Bravo Track", "Charlie Track"}) {
		t.Errorf("search2 songs = %v", got)
	}
}

// seedKenHandsUp mirrors a multi-artist track: HANDS UP is credited to Ken
// Carson and Giselle, but its title and album share no text with the query.
func seedKenHandsUp(t *testing.T, queries *sqlc.Queries) {
	t.Helper()
	ctx := t.Context()

	ken, err := queries.CreateArtist(ctx, "Ken Carson")
	if err != nil {
		t.Fatalf("creating Ken Carson: %v", err)
	}
	giselle, err := queries.CreateArtist(ctx, "Giselle")
	if err != nil {
		t.Fatalf("creating Giselle: %v", err)
	}
	album, err := queries.CreateAlbum(ctx, sqlc.CreateAlbumParams{Title: "A Great Chaos", ArtistID: ken.ID})
	if err != nil {
		t.Fatalf("creating album: %v", err)
	}
	track, err := queries.CreateTrack(ctx, sqlc.CreateTrackParams{
		Title: "HANDS UP", AlbumID: album.ID, ArtistID: ken.ID,
		DurationSeconds: 180, Path: "/music/hands-up.flac", Format: "flac",
	})
	if err != nil {
		t.Fatalf("creating track: %v", err)
	}
	for position, artistID := range []pgtype.UUID{ken.ID, giselle.ID} {
		if err := queries.CreateTrackArtist(ctx, sqlc.CreateTrackArtistParams{
			TrackID: track.ID, ArtistID: artistID, Position: int32(position),
		}); err != nil {
			t.Fatalf("linking track_artists: %v", err)
		}
	}
}

func TestGetSearchHandler_FindsSongByArtistName(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedKenHandsUp(t, queries)
	h := &Handler{Queries: queries}

	result := runSearch3(t, h, queries, "/rest/search3?u=alice&query=Ken&f=json")
	if got := entryNames(result.Song, "title"); !slices.Equal(got, []string{"HANDS UP"}) {
		t.Errorf("songs = %v, want [HANDS UP]", got)
	}
}

func TestGetSearchHandler_FindsAlbumByArtistName(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedKenHandsUp(t, queries)
	h := &Handler{Queries: queries}

	result := runSearch3(t, h, queries, "/rest/search3?u=alice&query=Ken&f=json")
	if got := entryNames(result.Album, "name"); !slices.Equal(got, []string{"A Great Chaos"}) {
		t.Errorf("albums = %v, want [A Great Chaos]", got)
	}
}

func TestGetLegacySearchHandler_ReturnsFlatMatchList(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist := seedNamedArtist(t, queries, "Findme")
	albums, err := queries.ListAlbumsByArtist(t.Context(), artist.ID)
	if err != nil || len(albums) == 0 {
		t.Fatalf("loading album: %v", err)
	}
	tracks, err := queries.ListTracksByAlbum(t.Context(), albums[0].ID)
	if err != nil || len(tracks) == 0 {
		t.Fatalf("loading track: %v", err)
	}
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/search?u=alice&any=Findme&f=json")
	rec := httptest.NewRecorder()
	h.GetLegacySearchHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			SearchResult struct {
				Match []map[string]any `json:"match"`
			} `json:"searchResult"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding search: %v\nbody: %s", err, rec.Body.String())
	}

	matches := payload.SubsonicResponse.SearchResult.Match
	if len(matches) != 3 {
		t.Fatalf("got %d matches, want artist+album+song: %+v", len(matches), matches)
	}
	byID := make(map[string]map[string]any, len(matches))
	for _, match := range matches {
		byID[match["id"].(string)] = match
	}
	if byID[artist.ID.String()]["isDir"] != true {
		t.Errorf("artist match = %+v, want isDir true", byID[artist.ID.String()])
	}
	if byID[albums[0].ID.String()]["isDir"] != true {
		t.Errorf("album match = %+v, want isDir true", byID[albums[0].ID.String()])
	}
	if byID[tracks[0].ID.String()]["isDir"] != false {
		t.Errorf("song match = %+v, want isDir false", byID[tracks[0].ID.String()])
	}

	pageReq := handlerRequest(t, queries, http.MethodGet,
		"/rest/search?u=alice&any=Findme&count=1&offset=1&f=json")
	pageRec := httptest.NewRecorder()
	h.GetLegacySearchHandler(pageRec, pageReq)
	if err := json.Unmarshal(pageRec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding paged search: %v", err)
	}
	if got := len(payload.SubsonicResponse.SearchResult.Match); got != 1 {
		t.Errorf("paged search returned %d matches, want 1", got)
	}
}

func TestGetStarredHandler_ReturnsLegacyChildAlbums(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Starred Song")
	for _, item := range []struct {
		itemType string
		id       pgtype.UUID
	}{
		{"track", track.ID},
		{"album", track.AlbumID},
		{"artist", track.ArtistID},
	} {
		if err := queries.StarItem(t.Context(), starItemParams(user.ID, item.itemType, item.id)); err != nil {
			t.Fatalf("starring %s: %v", item.itemType, err)
		}
	}
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getStarred?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetStarredHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Starred struct {
				Artist []map[string]any `json:"artist"`
				Album  []map[string]any `json:"album"`
				Song   []map[string]any `json:"song"`
			} `json:"starred"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getStarred: %v\nbody: %s", err, rec.Body.String())
	}
	starred := payload.SubsonicResponse.Starred
	if len(starred.Artist) != 1 || len(starred.Album) != 1 || len(starred.Song) != 1 {
		t.Fatalf("starred sections = %d/%d/%d, want 1/1/1",
			len(starred.Artist), len(starred.Album), len(starred.Song))
	}
	if starred.Album[0]["isDir"] != true || starred.Album[0]["parent"] != track.ArtistID.String() {
		t.Errorf("starred album child = %+v", starred.Album[0])
	}
}
