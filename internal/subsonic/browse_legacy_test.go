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

func TestGetIndexesHandler_GroupsArtistsAndReportsMetadata(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	artist := seedNamedArtist(t, queries, "Indexed Artist")
	if err := queries.StarItem(t.Context(), starItemParams(user.ID, "artist", artist.ID)); err != nil {
		t.Fatalf("starring artist: %v", err)
	}
	if err := queries.SetRating(t.Context(), sqlc.SetRatingParams{
		UserID: user.ID, ItemType: "artist", ItemID: artist.ID, Rating: 4,
	}); err != nil {
		t.Fatalf("rating artist: %v", err)
	}
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getIndexes?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetIndexesHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Indexes struct {
				IgnoredArticles string `json:"ignoredArticles"`
				LastModified    int64  `json:"lastModified"`
				Index           []struct {
					Name   string           `json:"name"`
					Artist []map[string]any `json:"artist"`
				} `json:"index"`
			} `json:"indexes"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getIndexes: %v\nbody: %s", err, rec.Body.String())
	}

	indexes := payload.SubsonicResponse.Indexes
	if indexes.IgnoredArticles == "" {
		t.Error("ignoredArticles is empty")
	}
	if indexes.LastModified <= 0 {
		t.Errorf("lastModified = %d, want milliseconds since epoch", indexes.LastModified)
	}
	if len(indexes.Index) != 1 || indexes.Index[0].Name != "I" {
		t.Fatalf("index = %+v, want one bucket named I", indexes.Index)
	}
	found := indexes.Index[0].Artist[0]
	if found["id"] != artist.ID.String() {
		t.Errorf("artist id = %v, want %s", found["id"], artist.ID.String())
	}
	if _, present := found["starred"]; !present {
		t.Error("starred artist is missing its starred field in getIndexes")
	}
	if found["userRating"] != float64(4) {
		t.Errorf("userRating = %v, want 4", found["userRating"])
	}
}

func TestGetMusicDirectoryHandler_MusicFolderShowsArtists(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist := seedNamedArtist(t, queries, "Folder Artist")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getMusicDirectory?u=alice&f=json&id=1")
	rec := httptest.NewRecorder()
	h.GetMusicDirectoryHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Directory struct {
				ID    string           `json:"id"`
				Name  string           `json:"name"`
				Child []map[string]any `json:"child"`
			} `json:"directory"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getMusicDirectory: %v\nbody: %s", err, rec.Body.String())
	}

	directory := payload.SubsonicResponse.Directory
	if directory.ID != "1" || directory.Name != "Music" {
		t.Errorf("directory = %+v, want the music folder", directory)
	}
	if len(directory.Child) != 1 {
		t.Fatalf("got %d children, want 1: %+v", len(directory.Child), directory.Child)
	}
	child := directory.Child[0]
	if child["id"] != artist.ID.String() || child["isDir"] != true || child["parent"] != "1" {
		t.Errorf("artist child = %+v, want id %s, isDir true, parent 1", child, artist.ID.String())
	}
}

func TestGetMusicDirectoryHandler_XMLChildrenAreFlat(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist := seedNamedArtist(t, queries, "Folder Artist")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getMusicDirectory?u=alice&id=1")
	rec := httptest.NewRecorder()
	h.GetMusicDirectoryHandler(rec, req)

	var payload struct {
		XMLName   xml.Name `xml:"subsonic-response"`
		Directory struct {
			Child []struct {
				ID    string `xml:"id,attr"`
				Title string `xml:"title,attr"`
				IsDir bool   `xml:"isDir,attr"`
			} `xml:"child"`
		} `xml:"directory"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding XML getMusicDirectory: %v\nbody: %s", err, rec.Body.String())
	}
	if len(payload.Directory.Child) != 1 {
		t.Fatalf("got %d children, want 1", len(payload.Directory.Child))
	}
	child := payload.Directory.Child[0]
	if child.ID != artist.ID.String() || child.Title != "Folder Artist" || !child.IsDir {
		t.Errorf("XML child = %+v", child)
	}
}

func TestGetMusicDirectoryHandler_ArtistShowsAlbumsAndAlbumShowsSongs(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist := seedNamedArtist(t, queries, "Folder Artist")
	albums, err := queries.ListAlbumsByArtist(t.Context(), artist.ID)
	if err != nil || len(albums) == 0 {
		t.Fatalf("loading album: %v", err)
	}
	tracks, err := queries.ListTracksByAlbum(t.Context(), albums[0].ID)
	if err != nil || len(tracks) == 0 {
		t.Fatalf("loading track: %v", err)
	}
	h := &Handler{Queries: queries}

	artistReq := handlerRequest(t, queries, http.MethodGet,
		"/rest/getMusicDirectory?u=alice&f=json&id="+artist.ID.String())
	artistRec := httptest.NewRecorder()
	h.GetMusicDirectoryHandler(artistRec, artistReq)

	var artistPayload struct {
		SubsonicResponse struct {
			Directory struct {
				Parent string           `json:"parent"`
				Child  []map[string]any `json:"child"`
			} `json:"directory"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(artistRec.Body.Bytes(), &artistPayload); err != nil {
		t.Fatalf("decoding artist directory: %v", err)
	}
	artistDirectory := artistPayload.SubsonicResponse.Directory
	if artistDirectory.Parent != "1" {
		t.Errorf("artist directory parent = %q, want 1", artistDirectory.Parent)
	}
	if len(artistDirectory.Child) != 1 {
		t.Fatalf("got %d album children, want 1", len(artistDirectory.Child))
	}
	albumChild := artistDirectory.Child[0]
	if albumChild["id"] != albums[0].ID.String() || albumChild["isDir"] != true ||
		albumChild["parent"] != artist.ID.String() {
		t.Errorf("album child = %+v", albumChild)
	}

	albumReq := handlerRequest(t, queries, http.MethodGet,
		"/rest/getMusicDirectory?u=alice&f=json&id="+albums[0].ID.String())
	albumRec := httptest.NewRecorder()
	h.GetMusicDirectoryHandler(albumRec, albumReq)

	var albumPayload struct {
		SubsonicResponse struct {
			Directory struct {
				Parent string           `json:"parent"`
				Child  []map[string]any `json:"child"`
			} `json:"directory"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(albumRec.Body.Bytes(), &albumPayload); err != nil {
		t.Fatalf("decoding album directory: %v", err)
	}
	albumDirectory := albumPayload.SubsonicResponse.Directory
	if albumDirectory.Parent != artist.ID.String() {
		t.Errorf("album directory parent = %q, want %q", albumDirectory.Parent, artist.ID.String())
	}
	if len(albumDirectory.Child) != 1 {
		t.Fatalf("got %d song children, want 1", len(albumDirectory.Child))
	}
	if albumDirectory.Child[0]["id"] != tracks[0].ID.String() ||
		albumDirectory.Child[0]["parent"] != albums[0].ID.String() {
		t.Errorf("song child = %+v", albumDirectory.Child[0])
	}
}

func TestGetMusicDirectoryHandler_Errors(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getMusicDirectory?u=alice")
	rec := httptest.NewRecorder()
	h.GetMusicDirectoryHandler(rec, req)
	assertErrorResponse(t, rec, rest.CodeMissingParameter)

	req = handlerRequest(t, queries, http.MethodGet, "/rest/getMusicDirectory?u=alice&id=not-a-uuid")
	rec = httptest.NewRecorder()
	h.GetMusicDirectoryHandler(rec, req)
	assertErrorResponse(t, rec, rest.CodeGeneric)

	req = handlerRequest(t, queries, http.MethodGet,
		"/rest/getMusicDirectory?u=alice&id=00000000-0000-0000-0000-000000000000")
	rec = httptest.NewRecorder()
	h.GetMusicDirectoryHandler(rec, req)
	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}
