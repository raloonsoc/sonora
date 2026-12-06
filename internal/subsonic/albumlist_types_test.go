package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

func TestGetAlbumListHandler_SupportsEveryType(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	artist, err := queries.CreateArtist(t.Context(), "List Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	first := seedGenreTrack(t, queries, artist, "First", "Rock", 1999)
	seedGenreTrack(t, queries, artist, "Second", "Jazz", 2020)
	if err := queries.SetRating(t.Context(), sqlc.SetRatingParams{
		UserID: user.ID, ItemType: "album", ItemID: first.AlbumID, Rating: 5,
	}); err != nil {
		t.Fatalf("rating album: %v", err)
	}
	if err := queries.StarItem(t.Context(), starItemParams(user.ID, "album", first.AlbumID)); err != nil {
		t.Fatalf("starring album: %v", err)
	}
	h := &Handler{Queries: queries}

	tests := []struct {
		name   string
		target string
	}{
		{"random", "/rest/getAlbumList2?u=alice&type=random"},
		{"newest", "/rest/getAlbumList2?u=alice&type=newest"},
		{"highest", "/rest/getAlbumList2?u=alice&type=highest"},
		{"frequent", "/rest/getAlbumList2?u=alice&type=frequent"},
		{"recent", "/rest/getAlbumList2?u=alice&type=recent"},
		{"alphabeticalByName", "/rest/getAlbumList2?u=alice&type=alphabeticalByName"},
		{"alphabeticalByArtist", "/rest/getAlbumList2?u=alice&type=alphabeticalByArtist"},
		{"starred", "/rest/getAlbumList2?u=alice&type=starred"},
		{"byYear", "/rest/getAlbumList2?u=alice&type=byYear&fromYear=2020&toYear=1990"},
		{"byGenre", "/rest/getAlbumList2?u=alice&type=byGenre&genre=Rock"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := handlerRequest(t, queries, http.MethodGet, tt.target+"&f=json")
			rec := httptest.NewRecorder()
			h.GetAlbumListHandler(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			var payload struct {
				SubsonicResponse struct {
					AlbumList2 struct {
						Album []struct {
							ID string `json:"id"`
						} `json:"album"`
					} `json:"albumList2"`
				} `json:"subsonic-response"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decoding getAlbumList2: %v\nbody: %s", err, rec.Body.String())
			}
			if len(payload.SubsonicResponse.AlbumList2.Album) == 0 {
				t.Errorf("%s returned no albums", tt.name)
			}
		})
	}
}

func TestGetAlbumListHandler_GenreIsAnXMLAttribute(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist, err := queries.CreateArtist(t.Context(), "List Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	seedGenreTrack(t, queries, artist, "First", "Rock", 1999)
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getAlbumList2?u=alice&type=alphabeticalByName&f=xml")
	rec := httptest.NewRecorder()
	h.GetAlbumListHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		XMLName    xml.Name `xml:"subsonic-response"`
		AlbumList2 struct {
			Album []struct {
				Genre string `xml:"genre,attr"`
			} `xml:"album"`
		} `xml:"albumList2"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding XML: %v\nbody: %s", err, rec.Body.String())
	}
	albums := payload.AlbumList2.Album
	if len(albums) != 1 || albums[0].Genre != "Rock" {
		t.Errorf("XML albums = %+v, want one album with genre as an attribute: %s", albums, rec.Body.String())
	}
}

func TestGetLegacyAlbumListHandler_UsesChildShape(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Listed Song")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/getAlbumList?u=alice&type=alphabeticalByName&f=json")
	rec := httptest.NewRecorder()
	h.GetLegacyAlbumListHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			AlbumList struct {
				Album []map[string]any `json:"album"`
			} `json:"albumList"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getAlbumList: %v\nbody: %s", err, rec.Body.String())
	}
	albums := payload.SubsonicResponse.AlbumList.Album
	if len(albums) != 1 || albums[0]["id"] != track.AlbumID.String() {
		t.Fatalf("albums = %+v, want the seeded album", albums)
	}
	if albums[0]["isDir"] != true || albums[0]["title"] != "Test Album" {
		t.Errorf("album child = %+v, want isDir true and the album title", albums[0])
	}
}

func TestGetAlbumListHandler_InvalidParameters(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	for name, target := range map[string]string{
		"missing type":          "/rest/getAlbumList2?u=alice",
		"byYear missing years":  "/rest/getAlbumList2?u=alice&type=byYear&fromYear=2000",
		"byGenre missing genre": "/rest/getAlbumList2?u=alice&type=byGenre",
	} {
		t.Run(name, func(t *testing.T) {
			req := handlerRequest(t, queries, http.MethodGet, target)
			rec := httptest.NewRecorder()
			h.GetAlbumListHandler(rec, req)
			assertErrorResponse(t, rec, rest.CodeMissingParameter)
		})
	}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getAlbumList2?u=alice&type=nope")
	rec := httptest.NewRecorder()
	h.GetAlbumListHandler(rec, req)
	assertErrorResponse(t, rec, rest.CodeGeneric)
}
