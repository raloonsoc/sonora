package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

func TestArtistAlbumCountMatchesGetArtistAcrossEndpoints(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")

	// Primary artist with 2 albums, featured-only artist with 0 albums, and a
	// composite album_artist row that is never linked via track_artists.
	alpha, err := queries.CreateArtist(t.Context(), "Alpha")
	if err != nil {
		t.Fatalf("creating alpha: %v", err)
	}
	beta, err := queries.CreateArtist(t.Context(), "Beta")
	if err != nil {
		t.Fatalf("creating beta: %v", err)
	}
	composite, err := queries.CreateArtist(t.Context(), "Alpha & Beta")
	if err != nil {
		t.Fatalf("creating composite artist: %v", err)
	}

	album1, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{Title: "First", ArtistID: alpha.ID})
	if err != nil {
		t.Fatalf("creating album1: %v", err)
	}
	album2, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{Title: "Second", ArtistID: alpha.ID})
	if err != nil {
		t.Fatalf("creating album2: %v", err)
	}
	if _, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{Title: "Collab", ArtistID: composite.ID}); err != nil {
		t.Fatalf("creating collab album: %v", err)
	}

	track1, err := queries.CreateTrack(t.Context(), sqlc.CreateTrackParams{
		Title: "One", AlbumID: album1.ID, ArtistID: alpha.ID, Path: "/music/one.flac", Format: "flac",
	})
	if err != nil {
		t.Fatalf("creating track1: %v", err)
	}
	track2, err := queries.CreateTrack(t.Context(), sqlc.CreateTrackParams{
		Title: "Two", AlbumID: album2.ID, ArtistID: alpha.ID, Path: "/music/two.flac", Format: "flac",
	})
	if err != nil {
		t.Fatalf("creating track2: %v", err)
	}
	for _, link := range []sqlc.CreateTrackArtistParams{
		{TrackID: track1.ID, ArtistID: alpha.ID, Position: 0},
		{TrackID: track1.ID, ArtistID: beta.ID, Position: 1}, // beta is featured-only
		{TrackID: track2.ID, ArtistID: alpha.ID, Position: 0},
	} {
		if err := queries.CreateTrackArtist(t.Context(), link); err != nil {
			t.Fatalf("linking track artist: %v", err)
		}
	}

	for _, id := range []sqlc.Artist{alpha, beta, composite} {
		if err := queries.StarItem(t.Context(), sqlc.StarItemParams{
			UserID: user.ID, ItemType: "artist", ItemID: id.ID,
		}); err != nil {
			t.Fatalf("starring artist %s: %v", id.Name, err)
		}
	}

	h := &Handler{Queries: queries}

	// Ground truth from getArtist.
	wantCounts := map[string]int{
		alpha.ID.String(): getArtistAlbumCount(t, h, queries, alpha.ID.String()),
		beta.ID.String():  getArtistAlbumCount(t, h, queries, beta.ID.String()),
	}
	if wantCounts[alpha.ID.String()] != 2 || wantCounts[beta.ID.String()] != 0 {
		t.Fatalf("getArtist albumCounts = %v, want alpha=2 beta=0", wantCounts)
	}

	assertCounts := func(name string, got []artistEntry, checkCompositeHidden bool) {
		t.Helper()
		seen := make(map[string]int, len(got))
		for _, a := range got {
			if checkCompositeHidden && a.ID == composite.ID.String() {
				t.Errorf("%s exposed composite album_artist %q", name, a.Name)
			}
			seen[a.ID] = a.AlbumCount
		}
		for id, want := range wantCounts {
			actual, ok := seen[id]
			if !ok {
				t.Errorf("%s missing artist %s", name, id)
				continue
			}
			if actual != want {
				t.Errorf("%s artist %s albumCount = %d, want %d", name, id, actual, want)
			}
		}
	}

	// getArtists
	{
		var resp artistsSubsonicResponse
		callJSON(t, h.GetArtistsHandler, queries, "/rest/getArtists?u=alice&f=json", &resp)
		var artists []artistEntry
		for _, idx := range resp.Artists.Index {
			artists = append(artists, idx.Artists...)
		}
		assertCounts("getArtists", artists, true)
	}

	// getIndexes
	{
		var resp indexesSubsonicResponse
		callJSON(t, h.GetIndexesHandler, queries, "/rest/getIndexes?u=alice&f=json", &resp)
		var artists []artistEntry
		for _, idx := range resp.Indexes.Index {
			artists = append(artists, idx.Artists...)
		}
		assertCounts("getIndexes", artists, true)
	}

	// search3
	{
		var resp search3SubsonicResponse
		callJSON(t, h.GetSearchHandler, queries, "/rest/search3?u=alice&query=&f=json", &resp)
		assertCounts("search3", resp.SearchResult3.Artist, true)
	}

	// search2
	{
		var resp search2SubsonicResponse
		callJSON(t, h.GetSearch2Handler, queries, "/rest/search2?u=alice&query=&f=json", &resp)
		assertCounts("search2", resp.SearchResult2.Artist, true)
	}

	// getStarred2
	{
		var resp starred2SubsonicResponse
		callJSON(t, h.GetStarred2Handler, queries, "/rest/getStarred2?u=alice&f=json", &resp)
		assertCounts("getStarred2", resp.Starred2.Artist, false)
	}

	// getStarred
	{
		var resp starredSubsonicResponse
		callJSON(t, h.GetStarredHandler, queries, "/rest/getStarred?u=alice&f=json", &resp)
		assertCounts("getStarred", resp.Starred.Artist, false)
	}
}

func getArtistAlbumCount(t *testing.T, h *Handler, queries *sqlc.Queries, artistID string) int {
	t.Helper()
	var resp artistWithAlbumsSubsonicResponse
	callJSON(t, h.GetArtistHandler, queries, "/rest/getArtist?u=alice&id="+artistID+"&f=json", &resp)
	return resp.Artist.AlbumCount
}

func callJSON(t *testing.T, handler func(http.ResponseWriter, *http.Request), queries *sqlc.Queries, target string, dest any) {
	t.Helper()
	rec := httptest.NewRecorder()
	handler(rec, handlerRequest(t, queries, http.MethodGet, target))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s status = %d, body = %s", target, rec.Code, rec.Body.String())
	}
	var wrapper struct {
		SubsonicResponse json.RawMessage `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wrapper); err != nil {
		t.Fatalf("%s decoding envelope: %v\nbody: %s", target, err, rec.Body.String())
	}
	if err := json.Unmarshal(wrapper.SubsonicResponse, dest); err != nil {
		t.Fatalf("%s decoding subsonic-response: %v\nbody: %s", target, err, wrapper.SubsonicResponse)
	}
}
