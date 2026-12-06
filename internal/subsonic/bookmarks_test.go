package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

func TestCreateBookmarkHandler_CreatesAndUpserts(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Song A")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createBookmark?u=alice&id="+track.ID.String()+"&position=1000&comment=first&f=json")
	rec := httptest.NewRecorder()
	h.CreateBookmarkHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	req = handlerRequest(t, queries, http.MethodGet, "/rest/createBookmark?u=alice&id="+track.ID.String()+"&position=2000&comment=second&f=json")
	rec = httptest.NewRecorder()
	h.CreateBookmarkHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	bookmarks, err := queries.ListBookmarksByUser(t.Context(), user.ID)
	if err != nil {
		t.Fatalf("listing bookmarks: %v", err)
	}
	if len(bookmarks) != 1 {
		t.Fatalf("bookmarks = %d, want 1 after upsert", len(bookmarks))
	}
	if bookmarks[0].PositionMs != 2000 {
		t.Errorf("position = %d, want 2000", bookmarks[0].PositionMs)
	}
	if bookmarks[0].Comment != "second" {
		t.Errorf("comment = %q, want %q", bookmarks[0].Comment, "second")
	}
}

func TestGetBookmarksHandler_ReturnsEntries(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Song A")
	h := &Handler{Queries: queries}

	for _, position := range []string{"1500", "2500"} {
		req := handlerRequest(t, queries, http.MethodGet, "/rest/createBookmark?u=alice&id="+track.ID.String()+"&position="+position)
		rec := httptest.NewRecorder()
		h.CreateBookmarkHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("creating bookmark: status = %d, body = %s", rec.Code, rec.Body.String())
		}
	}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getBookmarks?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetBookmarksHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Bookmarks struct {
				Bookmark []struct {
					Position int64  `json:"position"`
					Username string `json:"username"`
					Comment  string `json:"comment"`
					Created  string `json:"created"`
					Changed  string `json:"changed"`
					Entry    struct {
						ID               string `json:"id"`
						BookmarkPosition *int64 `json:"bookmarkPosition"`
						Album            string `json:"album"`
						Artist           string `json:"artist"`
					} `json:"entry"`
				} `json:"bookmark"`
			} `json:"bookmarks"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}

	bookmarks := payload.SubsonicResponse.Bookmarks.Bookmark
	if len(bookmarks) != 1 {
		t.Fatalf("bookmark entries = %d, want 1 (same track upserts)", len(bookmarks))
	}
	bookmark := bookmarks[0]
	if bookmark.Entry.ID != track.ID.String() {
		t.Errorf("entry.id = %q, want %q", bookmark.Entry.ID, track.ID.String())
	}
	if bookmark.Entry.Album != "Test Album" {
		t.Errorf("entry.album = %q, want Test Album", bookmark.Entry.Album)
	}
	if bookmark.Entry.Artist != "Test Artist" {
		t.Errorf("entry.artist = %q, want Test Artist", bookmark.Entry.Artist)
	}
	if bookmark.Entry.BookmarkPosition == nil || *bookmark.Entry.BookmarkPosition != 2500 {
		t.Errorf("entry.bookmarkPosition = %v, want 2500", bookmark.Entry.BookmarkPosition)
	}
	if bookmark.Position != 2500 {
		t.Errorf("position = %d, want 2500", bookmark.Position)
	}
	if bookmark.Username != "alice" {
		t.Errorf("username = %q, want alice", bookmark.Username)
	}
	if bookmark.Created == "" || bookmark.Changed == "" {
		t.Error("created/changed timestamps are empty")
	}
}

func TestGetBookmarksHandler_Empty(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getBookmarks?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetBookmarksHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		SubsonicResponse struct {
			Bookmarks struct {
				Bookmark []json.RawMessage `json:"bookmark"`
			} `json:"bookmarks"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}
	if len(payload.SubsonicResponse.Bookmarks.Bookmark) != 0 {
		t.Error("bookmark array is not empty")
	}
}

func TestDeleteBookmarkHandler_Deletes(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Song A")
	if _, err := queries.UpsertBookmark(t.Context(), sqlc.UpsertBookmarkParams{
		UserID: user.ID, TrackID: track.ID, PositionMs: 1000,
	}); err != nil {
		t.Fatalf("seeding bookmark: %v", err)
	}
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/deleteBookmark?u=alice&id="+track.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.DeleteBookmarkHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	bookmarks, err := queries.ListBookmarksByUser(t.Context(), user.ID)
	if err != nil {
		t.Fatalf("listing bookmarks: %v", err)
	}
	if len(bookmarks) != 0 {
		t.Error("bookmark was not deleted")
	}
}

func TestCreateBookmarkHandler_MissingID(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createBookmark?u=alice&position=1000")
	rec := httptest.NewRecorder()
	h.CreateBookmarkHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestCreateBookmarkHandler_MissingPosition(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Song A")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createBookmark?u=alice&id="+track.ID.String())
	rec := httptest.NewRecorder()
	h.CreateBookmarkHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestCreateBookmarkHandler_UnknownTrack(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createBookmark?u=alice&id=11111111-1111-1111-1111-111111111111&position=1000")
	rec := httptest.NewRecorder()
	h.CreateBookmarkHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestCreateBookmarkHandler_InvalidID(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createBookmark?u=alice&id=not-a-uuid&position=1000")
	rec := httptest.NewRecorder()
	h.CreateBookmarkHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeGeneric)
}
