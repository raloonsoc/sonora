package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type nowPlayingTestEntry struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	MinutesAgo int    `json:"minutesAgo"`
	PlayerID   int    `json:"playerId"`
	PlayerName string `json:"playerName"`
}

func getNowPlayingEntries(t *testing.T, h *Handler, queries *sqlc.Queries, target string) []nowPlayingTestEntry {
	t.Helper()

	req := handlerRequest(t, queries, http.MethodGet, target)
	rec := httptest.NewRecorder()
	h.GetNowPlayingHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("getNowPlaying status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			NowPlaying struct {
				Entry []nowPlayingTestEntry `json:"entry"`
			} `json:"nowPlaying"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getNowPlaying: %v\nbody: %s", err, rec.Body.String())
	}
	return payload.SubsonicResponse.NowPlaying.Entry
}

func TestGetNowPlayingHandler_ShowsSubmissionFalseScrobble(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Playing Song")
	h := &Handler{Queries: queries}

	scrobbleReq := handlerRequest(t, queries, http.MethodGet,
		"/rest/scrobble?u=alice&c=TestClient&id="+track.ID.String()+"&submission=false")
	scrobbleRec := httptest.NewRecorder()
	h.ScrobbleHandler(scrobbleRec, scrobbleReq)
	if scrobbleRec.Code != http.StatusOK {
		t.Fatalf("scrobble status = %d, body = %s", scrobbleRec.Code, scrobbleRec.Body.String())
	}

	entries := getNowPlayingEntries(t, h, queries, "/rest/getNowPlaying?u=alice&f=json")
	if len(entries) != 1 {
		t.Fatalf("got %d now-playing entries, want 1: %+v", len(entries), entries)
	}
	entry := entries[0]
	if entry.ID != track.ID.String() || entry.Username != "alice" {
		t.Errorf("entry = %+v, want track %s played by alice", entry, track.ID.String())
	}
	if entry.MinutesAgo != 0 {
		t.Errorf("minutesAgo = %d, want 0", entry.MinutesAgo)
	}
	if entry.PlayerName != "TestClient" {
		t.Errorf("playerName = %q, want TestClient", entry.PlayerName)
	}
}

func TestGetNowPlayingHandler_XMLKeepsEmbeddedChildAttributes(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Playing Song")
	h := &Handler{Queries: queries}

	h.noteStreamStart(handlerRequest(t, queries, http.MethodGet, "/rest/stream?u=alice&c=XmlClient"), track)

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getNowPlaying?u=alice")
	rec := httptest.NewRecorder()
	h.GetNowPlayingHandler(rec, req)

	var payload struct {
		XMLName    xml.Name `xml:"subsonic-response"`
		NowPlaying struct {
			Entry []struct {
				ID         string `xml:"id,attr"`
				Username   string `xml:"username,attr"`
				MinutesAgo int    `xml:"minutesAgo,attr"`
				PlayerName string `xml:"playerName,attr"`
			} `xml:"entry"`
		} `xml:"nowPlaying"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding XML getNowPlaying: %v\nbody: %s", err, rec.Body.String())
	}
	if len(payload.NowPlaying.Entry) != 1 {
		t.Fatalf("got %d entries, want 1", len(payload.NowPlaying.Entry))
	}
	entry := payload.NowPlaying.Entry[0]
	if entry.ID != track.ID.String() || entry.Username != "alice" || entry.PlayerName != "XmlClient" {
		t.Errorf("XML entry = %+v", entry)
	}
}

// A client prefetching the next track opens a second /rest/stream request
// while the current one plays; that stream start must not steal the row.
func TestNowPlaying_StreamPrefetchKeepsCurrentTrack(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	current := seedArtistAlbumTrack(t, queries, "Current Song")
	next := seedArtistAlbumTrack(t, queries, "Next Song")
	h := &Handler{Queries: queries}

	h.noteStreamStart(handlerRequest(t, queries, http.MethodGet, "/rest/stream?u=alice&c=PlayerA"), current)
	h.noteStreamStart(handlerRequest(t, queries, http.MethodGet, "/rest/stream?u=alice&c=PlayerA&id="+next.ID.String()), next)

	entries := getNowPlayingEntries(t, h, queries, "/rest/getNowPlaying?u=alice&f=json")
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1: %+v", len(entries), entries)
	}
	if entries[0].ID != current.ID.String() {
		t.Errorf("entry = %s, want prefetch target %s to be ignored and current %s kept",
			entries[0].ID, next.ID.String(), current.ID.String())
	}
}

// submission=false is the client saying what it is actually playing, so it
// must replace a stream-derived entry.
func TestNowPlaying_ScrobbleReplacesStreamEntry(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	current := seedArtistAlbumTrack(t, queries, "Current Song")
	next := seedArtistAlbumTrack(t, queries, "Next Song")
	h := &Handler{Queries: queries}

	h.noteStreamStart(handlerRequest(t, queries, http.MethodGet, "/rest/stream?u=alice&c=PlayerA"), current)

	scrobbleReq := handlerRequest(t, queries, http.MethodGet,
		"/rest/scrobble?u=alice&c=PlayerA&id="+next.ID.String()+"&submission=false")
	scrobbleRec := httptest.NewRecorder()
	h.ScrobbleHandler(scrobbleRec, scrobbleReq)
	if scrobbleRec.Code != http.StatusOK {
		t.Fatalf("scrobble status = %d, body = %s", scrobbleRec.Code, scrobbleRec.Body.String())
	}

	entries := getNowPlayingEntries(t, h, queries, "/rest/getNowPlaying?u=alice&f=json")
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1: %+v", len(entries), entries)
	}
	if entries[0].ID != next.ID.String() {
		t.Errorf("entry = %s, want scrobbled track %s", entries[0].ID, next.ID.String())
	}
}

func TestNowPlaying_KeepsOneEntryPerClient(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Playing Song")
	h := &Handler{Queries: queries}

	h.noteStreamStart(handlerRequest(t, queries, http.MethodGet, "/rest/stream?u=alice&c=PlayerA"), track)
	h.noteStreamStart(handlerRequest(t, queries, http.MethodGet, "/rest/stream?u=alice&c=PlayerB"), track)

	entries := getNowPlayingEntries(t, h, queries, "/rest/getNowPlaying?u=alice&f=json")
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want one per client: %+v", len(entries), entries)
	}
	clients := map[string]bool{entries[0].PlayerName: true, entries[1].PlayerName: true}
	if !clients["PlayerA"] || !clients["PlayerB"] {
		t.Errorf("clients = %v, want PlayerA and PlayerB", clients)
	}
}

func TestNowPlayingTracker_ExpiresStaleEntries(t *testing.T) {
	user := sqlc.User{ID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, Username: "alice"}
	track := sqlc.Track{ID: pgtype.UUID{Bytes: [16]byte{2}, Valid: true}, DurationSeconds: 180}
	now := time.Now()

	var tracker nowPlayingTracker
	tracker.record(now.Add(-11*time.Minute), user, "PlayerA", track, false)
	tracker.record(now, user, "PlayerB", track, false)

	states := tracker.snapshot(now)
	if len(states) != 1 || states[0].Client != "PlayerB" {
		t.Errorf("states = %+v, want only the live PlayerB entry", states)
	}
}

func TestNowPlayingTracker_SameTrackKeepsStartTime(t *testing.T) {
	user := sqlc.User{ID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, Username: "alice"}
	track := sqlc.Track{ID: pgtype.UUID{Bytes: [16]byte{2}, Valid: true}, DurationSeconds: 180}
	now := time.Now()
	start := now.Add(-5 * time.Minute)

	var tracker nowPlayingTracker
	tracker.record(start, user, "PlayerA", track, true)
	tracker.record(now, user, "PlayerA", track, true)

	states := tracker.snapshot(now)
	if len(states) != 1 {
		t.Fatalf("got %d states, want 1", len(states))
	}
	if !states[0].StartedAt.Equal(start) {
		t.Errorf("startedAt = %v, want original %v", states[0].StartedAt, start)
	}
}

func TestGetNowPlayingHandler_RequiresAuthenticatedUser(t *testing.T) {
	queries := testQueries(t)
	h := &Handler{Queries: queries}

	req := httptest.NewRequest(http.MethodGet, "/rest/getNowPlaying", nil)
	rec := httptest.NewRecorder()
	h.GetNowPlayingHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}
