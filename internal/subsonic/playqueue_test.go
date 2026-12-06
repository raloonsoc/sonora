package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type playQueuePayload struct {
	SubsonicResponse struct {
		PlayQueue struct {
			Current   string `json:"current"`
			Position  int64  `json:"position"`
			Username  string `json:"username"`
			Changed   string `json:"changed"`
			ChangedBy string `json:"changedBy"`
			Entry     []struct {
				ID string `json:"id"`
			} `json:"entry"`
		} `json:"playQueue"`
	} `json:"subsonic-response"`
}

func playQueueTarget(user string, ids []sqlc.Track, extra url.Values) string {
	values := url.Values{"u": {user}, "f": {"json"}}
	for _, track := range ids {
		values.Add("id", track.ID.String())
	}
	for key, entries := range extra {
		for _, entry := range entries {
			values.Set(key, entry)
		}
	}
	return "/rest/savePlayQueue?" + values.Encode()
}

func TestSavePlayQueueHandler_SavesAndGetReturns(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	tracks := []sqlc.Track{
		seedArtistAlbumTrack(t, queries, "Track A"),
		seedArtistAlbumTrack(t, queries, "Track B"),
		seedArtistAlbumTrack(t, queries, "Track C"),
	}
	h := &Handler{Queries: queries}

	target := playQueueTarget("alice", tracks, url.Values{
		"current":  {tracks[1].ID.String()},
		"position": {"1234"},
		"c":        {"Feishin"},
	})
	req := handlerRequest(t, queries, http.MethodGet, target)
	rec := httptest.NewRecorder()
	h.SavePlayQueueHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	req = handlerRequest(t, queries, http.MethodGet, "/rest/getPlayQueue?u=alice&f=json")
	rec = httptest.NewRecorder()
	h.GetPlayQueueHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload playQueuePayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}

	queue := payload.SubsonicResponse.PlayQueue
	if queue.Current != tracks[1].ID.String() {
		t.Errorf("current = %q, want %q", queue.Current, tracks[1].ID.String())
	}
	if queue.Position != 1234 {
		t.Errorf("position = %d, want 1234", queue.Position)
	}
	if queue.Username != "alice" {
		t.Errorf("username = %q, want alice", queue.Username)
	}
	if queue.ChangedBy != "Feishin" {
		t.Errorf("changedBy = %q, want Feishin", queue.ChangedBy)
	}
	if queue.Changed == "" {
		t.Error("changed is empty")
	}
	if len(queue.Entry) != 3 {
		t.Fatalf("entries = %d, want 3", len(queue.Entry))
	}
	for i, entry := range queue.Entry {
		if entry.ID != tracks[i].ID.String() {
			t.Errorf("entry[%d].id = %q, want %q", i, entry.ID, tracks[i].ID.String())
		}
	}
}

func TestSavePlayQueueHandler_ClearsWithNoIDs(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track A")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, playQueueTarget("alice", []sqlc.Track{track}, url.Values{"current": {track.ID.String()}}))
	rec := httptest.NewRecorder()
	h.SavePlayQueueHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("saving queue: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	req = handlerRequest(t, queries, http.MethodGet, "/rest/savePlayQueue?u=alice&f=json")
	rec = httptest.NewRecorder()
	h.SavePlayQueueHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("clearing queue: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	req = handlerRequest(t, queries, http.MethodGet, "/rest/getPlayQueue?u=alice&f=json")
	rec = httptest.NewRecorder()
	h.GetPlayQueueHandler(rec, req)
	var payload playQueuePayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}
	queue := payload.SubsonicResponse.PlayQueue
	if queue.Current != "" || len(queue.Entry) != 0 {
		t.Errorf("queue was not cleared: current=%q entries=%d", queue.Current, len(queue.Entry))
	}
}

func TestGetPlayQueueHandler_EmptyWhenUnset(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getPlayQueue?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetPlayQueueHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload playQueuePayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}
	if payload.SubsonicResponse.PlayQueue.Current != "" {
		t.Errorf("unexpected current %q on empty queue", payload.SubsonicResponse.PlayQueue.Current)
	}
	if len(payload.SubsonicResponse.PlayQueue.Entry) != 0 {
		t.Errorf("entries = %d, want 0", len(payload.SubsonicResponse.PlayQueue.Entry))
	}
}

func TestGetPlayQueueHandlers_EmptyQueueIncludesRequiredFields(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	for name, key := range map[string]string{
		"getPlayQueue":        "playQueue",
		"getPlayQueueByIndex": "playQueueByIndex",
	} {
		t.Run(name, func(t *testing.T) {
			req := handlerRequest(t, queries, http.MethodGet, "/rest/"+name+"?u=alice&f=json")
			rec := httptest.NewRecorder()
			if name == "getPlayQueue" {
				h.GetPlayQueueHandler(rec, req)
			} else {
				h.GetPlayQueueByIndexHandler(rec, req)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
			}
			response, ok := payload["subsonic-response"].(map[string]any)
			if !ok {
				t.Fatalf("missing subsonic-response: %s", rec.Body.String())
			}
			queue, ok := response[key].(map[string]any)
			if !ok {
				t.Fatalf("missing %s: %s", key, rec.Body.String())
			}
			for _, field := range []string{"changed", "changedBy"} {
				if _, present := queue[field]; !present {
					t.Errorf("%s is missing %q: %s", key, field, rec.Body.String())
				}
			}
		})
	}
}

func TestSavePlayQueueHandler_CurrentNotInQueueFallsBackToFirst(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	tracks := []sqlc.Track{
		seedArtistAlbumTrack(t, queries, "Track A"),
		seedArtistAlbumTrack(t, queries, "Track B"),
	}
	h := &Handler{Queries: queries}

	target := playQueueTarget("alice", tracks, url.Values{"current": {"11111111-1111-1111-1111-111111111111"}})
	req := handlerRequest(t, queries, http.MethodGet, target)
	rec := httptest.NewRecorder()
	h.SavePlayQueueHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	queue, entries, found, err := h.playQueue(req, user)
	if err != nil {
		t.Fatalf("loading queue: %v", err)
	}
	if !found {
		t.Fatal("queue not saved")
	}
	if queue.CurrentTrackID.String() != tracks[0].ID.String() {
		t.Errorf("current = %q, want first track %q", queue.CurrentTrackID.String(), tracks[0].ID.String())
	}
	if len(entries) != 2 {
		t.Errorf("entries = %d, want 2", len(entries))
	}
}

func TestSavePlayQueueHandler_InvalidID(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/savePlayQueue?u=alice&id=not-a-uuid")
	rec := httptest.NewRecorder()
	h.SavePlayQueueHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeGeneric)
}

func TestSavePlayQueueByIndexHandler_SavesAndGetReturns(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	tracks := []sqlc.Track{
		seedArtistAlbumTrack(t, queries, "Track A"),
		seedArtistAlbumTrack(t, queries, "Track B"),
	}
	h := &Handler{Queries: queries}

	values := url.Values{"u": {"alice"}, "f": {"json"}, "currentIndex": {"1"}, "position": {"42"}, "c": {"Feishin"}}
	for _, track := range tracks {
		values.Add("id", track.ID.String())
	}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/savePlayQueueByIndex?"+values.Encode())
	rec := httptest.NewRecorder()
	h.SavePlayQueueByIndexHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	req = handlerRequest(t, queries, http.MethodGet, "/rest/getPlayQueueByIndex?u=alice&f=json")
	rec = httptest.NewRecorder()
	h.GetPlayQueueByIndexHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		SubsonicResponse struct {
			PlayQueueByIndex struct {
				CurrentIndex *int   `json:"currentIndex"`
				Position     int64  `json:"position"`
				ChangedBy    string `json:"changedBy"`
				Entry        []struct {
					ID string `json:"id"`
				} `json:"entry"`
			} `json:"playQueueByIndex"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}
	queue := payload.SubsonicResponse.PlayQueueByIndex
	if queue.CurrentIndex == nil || *queue.CurrentIndex != 1 {
		t.Errorf("currentIndex = %v, want 1", queue.CurrentIndex)
	}
	if queue.Position != 42 {
		t.Errorf("position = %d, want 42", queue.Position)
	}
	if queue.ChangedBy != "Feishin" {
		t.Errorf("changedBy = %q, want Feishin", queue.ChangedBy)
	}
	if len(queue.Entry) != 2 || queue.Entry[1].ID != tracks[1].ID.String() {
		t.Errorf("entries = %+v, want the saved queue", queue.Entry)
	}
}

func TestSavePlayQueueByIndexHandler_OutOfRange(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track A")
	h := &Handler{Queries: queries}

	values := url.Values{"u": {"alice"}, "currentIndex": {"3"}}
	values.Add("id", track.ID.String())
	req := handlerRequest(t, queries, http.MethodGet, "/rest/savePlayQueueByIndex?"+values.Encode())
	rec := httptest.NewRecorder()
	h.SavePlayQueueByIndexHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestSavePlayQueueByIndexHandler_MissingCurrentIndex(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track A")
	h := &Handler{Queries: queries}

	values := url.Values{"u": {"alice"}}
	values.Add("id", track.ID.String())
	req := handlerRequest(t, queries, http.MethodGet, "/rest/savePlayQueueByIndex?"+values.Encode())
	rec := httptest.NewRecorder()
	h.SavePlayQueueByIndexHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestSavePlayQueueByIndexHandler_ClearsWithoutIDs(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track A")
	h := &Handler{Queries: queries}

	values := url.Values{"u": {"alice"}, "currentIndex": {"0"}}
	values.Add("id", track.ID.String())
	req := handlerRequest(t, queries, http.MethodGet, "/rest/savePlayQueueByIndex?"+values.Encode())
	rec := httptest.NewRecorder()
	h.SavePlayQueueByIndexHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("saving queue: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	req = handlerRequest(t, queries, http.MethodGet, "/rest/savePlayQueueByIndex?u=alice&currentIndex=0&f=json")
	rec = httptest.NewRecorder()
	h.SavePlayQueueByIndexHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("clearing queue: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	req = handlerRequest(t, queries, http.MethodGet, "/rest/getPlayQueueByIndex?u=alice&f=json")
	rec = httptest.NewRecorder()
	h.GetPlayQueueByIndexHandler(rec, req)
	var payload struct {
		SubsonicResponse struct {
			PlayQueueByIndex struct {
				CurrentIndex *int              `json:"currentIndex"`
				Entry        []json.RawMessage `json:"entry"`
			} `json:"playQueueByIndex"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}
	queue := payload.SubsonicResponse.PlayQueueByIndex
	if queue.CurrentIndex != nil {
		t.Errorf("currentIndex = %v, want nil after clear", *queue.CurrentIndex)
	}
	if len(queue.Entry) != 0 {
		t.Errorf("entries = %d, want 0 after clear", len(queue.Entry))
	}
}
