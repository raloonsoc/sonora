package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raloonsoc/sonora/internal/rest"
)

func TestSetRatingHandler_StoresTrackRating(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Rated Song")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/setRating?u=alice&id="+track.ID.String()+"&rating=5")
	rec := httptest.NewRecorder()
	h.SetRatingHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	songReq := handlerRequest(t, queries, http.MethodGet,
		"/rest/getSong?u=alice&f=json&id="+track.ID.String())
	songRec := httptest.NewRecorder()
	h.GetSongHandler(songRec, songReq)

	var payload struct {
		SubsonicResponse struct {
			Song struct {
				UserRating int `json:"userRating"`
			} `json:"song"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(songRec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getSong: %v\nbody: %s", err, songRec.Body.String())
	}
	if payload.SubsonicResponse.Song.UserRating != 5 {
		t.Errorf("userRating = %d, want 5", payload.SubsonicResponse.Song.UserRating)
	}
}

func TestSetRatingHandler_RatingZeroRemovesRating(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Rated Song")
	h := &Handler{Queries: queries}

	for _, rating := range []string{"4", "0"} {
		req := handlerRequest(t, queries, http.MethodGet,
			"/rest/setRating?u=alice&id="+track.ID.String()+"&rating="+rating)
		rec := httptest.NewRecorder()
		h.SetRatingHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("rating %s: status = %d, body = %s", rating, rec.Code, rec.Body.String())
		}
	}

	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/getSong?u=alice&f=json&id="+track.ID.String())
	rec := httptest.NewRecorder()
	h.GetSongHandler(rec, req)

	var payload struct {
		SubsonicResponse struct {
			Song map[string]any `json:"song"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getSong: %v\nbody: %s", err, rec.Body.String())
	}
	if _, present := payload.SubsonicResponse.Song["userRating"]; present {
		t.Error(`rating 0 must remove the "userRating" field`)
	}
}

func TestSetRatingHandler_ResolvesAlbumsAndArtists(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Rated Song")
	h := &Handler{Queries: queries}

	for _, id := range []string{track.AlbumID.String(), track.ArtistID.String()} {
		req := handlerRequest(t, queries, http.MethodGet,
			"/rest/setRating?u=alice&id="+id+"&rating=3")
		rec := httptest.NewRecorder()
		h.SetRatingHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("id %s: status = %d, body = %s", id, rec.Code, rec.Body.String())
		}
	}

	albumReq := handlerRequest(t, queries, http.MethodGet,
		"/rest/getAlbum?u=alice&f=json&id="+track.AlbumID.String())
	albumRec := httptest.NewRecorder()
	h.GetAlbumHandler(albumRec, albumReq)
	var albumPayload struct {
		SubsonicResponse struct {
			Album struct {
				UserRating int `json:"userRating"`
			} `json:"album"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(albumRec.Body.Bytes(), &albumPayload); err != nil {
		t.Fatalf("decoding getAlbum: %v", err)
	}
	if albumPayload.SubsonicResponse.Album.UserRating != 3 {
		t.Errorf("album userRating = %d, want 3", albumPayload.SubsonicResponse.Album.UserRating)
	}

	artistReq := handlerRequest(t, queries, http.MethodGet,
		"/rest/getArtist?u=alice&f=json&id="+track.ArtistID.String())
	artistRec := httptest.NewRecorder()
	h.GetArtistHandler(artistRec, artistReq)
	var artistPayload struct {
		SubsonicResponse struct {
			Artist struct {
				UserRating int `json:"userRating"`
			} `json:"artist"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(artistRec.Body.Bytes(), &artistPayload); err != nil {
		t.Fatalf("decoding getArtist: %v", err)
	}
	if artistPayload.SubsonicResponse.Artist.UserRating != 3 {
		t.Errorf("artist userRating = %d, want 3", artistPayload.SubsonicResponse.Artist.UserRating)
	}
}

func TestGetAlbumListHandler_HighestSortsByUserRating(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	low := seedArtistAlbumTrack(t, queries, "Low")
	high := seedArtistAlbumTrack(t, queries, "High")
	h := &Handler{Queries: queries}

	for _, item := range []struct {
		id     string
		rating string
	}{
		{low.AlbumID.String(), "2"},
		{high.AlbumID.String(), "5"},
	} {
		req := handlerRequest(t, queries, http.MethodGet,
			"/rest/setRating?u=alice&id="+item.id+"&rating="+item.rating)
		rec := httptest.NewRecorder()
		h.SetRatingHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("setting rating: %s", rec.Body.String())
		}
	}

	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/getAlbumList2?u=alice&type=highest&f=json")
	rec := httptest.NewRecorder()
	h.GetAlbumListHandler(rec, req)

	var payload struct {
		SubsonicResponse struct {
			AlbumList2 struct {
				Album []struct {
					ID         string `json:"id"`
					UserRating int    `json:"userRating"`
				} `json:"album"`
			} `json:"albumList2"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getAlbumList2: %v\nbody: %s", err, rec.Body.String())
	}
	albums := payload.SubsonicResponse.AlbumList2.Album
	if len(albums) != 2 {
		t.Fatalf("got %d rated albums, want 2: %+v", len(albums), albums)
	}
	if albums[0].ID != high.AlbumID.String() || albums[0].UserRating != 5 {
		t.Errorf("first album = %+v, want the 5-star album %s", albums[0], high.AlbumID.String())
	}
}

func TestSetRatingHandler_MissingParameters(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Rated Song")
	h := &Handler{Queries: queries}

	for _, target := range []string{
		"/rest/setRating?u=alice&rating=3",
		"/rest/setRating?u=alice&id=" + track.ID.String(),
	} {
		req := handlerRequest(t, queries, http.MethodGet, target)
		rec := httptest.NewRecorder()
		h.SetRatingHandler(rec, req)
		assertErrorResponse(t, rec, rest.CodeMissingParameter)
	}
}

func TestSetRatingHandler_InvalidValues(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Rated Song")
	h := &Handler{Queries: queries}

	for _, target := range []string{
		"/rest/setRating?u=alice&id=not-a-uuid&rating=3",
		"/rest/setRating?u=alice&id=" + track.ID.String() + "&rating=6",
		"/rest/setRating?u=alice&id=" + track.ID.String() + "&rating=abc",
	} {
		req := handlerRequest(t, queries, http.MethodGet, target)
		rec := httptest.NewRecorder()
		h.SetRatingHandler(rec, req)
		assertErrorResponse(t, rec, rest.CodeGeneric)
	}
}

func TestSetRatingHandler_UnknownItem(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/setRating?u=alice&id=00000000-0000-0000-0000-000000000000&rating=3")
	rec := httptest.NewRecorder()
	h.SetRatingHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestSetRatingHandler_RequiresAuthenticatedUser(t *testing.T) {
	queries := testQueries(t)
	track := seedArtistAlbumTrack(t, queries, "Rated Song")
	h := &Handler{Queries: queries}

	req := httptest.NewRequest(http.MethodGet,
		"/rest/setRating?id="+track.ID.String()+"&rating=3", nil)
	rec := httptest.NewRecorder()
	h.SetRatingHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}
