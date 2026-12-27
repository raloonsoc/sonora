package subsonic

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

func TestCreatePlaylistHandler_ByName(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track One")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?u=alice&name=Road+Trip&songId="+track.ID.String())
	rec := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Playlist struct {
				Name      string `json:"name"`
				Owner     string `json:"owner"`
				SongCount int    `json:"songCount"`
				Duration  int    `json:"duration"`
				Entry     []struct {
					ID string `json:"id"`
				} `json:"entry"`
			} `json:"playlist"`
		} `json:"subsonic-response"`
	}
	req2 := handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?u=alice&name=Road+Trip&songId="+track.ID.String()+"&f=json")
	rec2 := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec2, req2)
	if err := json.Unmarshal(rec2.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec2.Body.String())
	}

	if payload.SubsonicResponse.Playlist.Name != "Road Trip" {
		t.Errorf("name = %q, want %q", payload.SubsonicResponse.Playlist.Name, "Road Trip")
	}
	if payload.SubsonicResponse.Playlist.Owner != "alice" {
		t.Errorf("owner = %q, want %q", payload.SubsonicResponse.Playlist.Owner, "alice")
	}
	if payload.SubsonicResponse.Playlist.SongCount != 1 {
		t.Errorf("songCount = %d, want 1", payload.SubsonicResponse.Playlist.SongCount)
	}
	if payload.SubsonicResponse.Playlist.Duration != 180 {
		t.Errorf("duration = %d, want 180", payload.SubsonicResponse.Playlist.Duration)
	}
	if entries := payload.SubsonicResponse.Playlist.Entry; len(entries) != 1 || entries[0].ID != track.ID.String() {
		t.Errorf("entry = %+v, want the created track", entries)
	}

	playlists, err := queries.ListPlaylistsByOwner(t.Context(), user.ID)
	if err != nil || len(playlists) != 2 { // one from each request above
		t.Fatalf("ListPlaylistsByOwner: %v, %d playlists", err, len(playlists))
	}
}

func TestCreatePlaylistHandler_FormPostRepeatedSongIDs(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	trackA := seedArtistAlbumTrack(t, queries, "Track A")
	trackB := seedArtistAlbumTrack(t, queries, "Track B")
	h := &Handler{Queries: queries}

	form := url.Values{"name": {"Road Trip"}, "f": {"json"}}
	form.Add("songId", trackA.ID.String())
	form.Add("songId", trackB.ID.String())
	req := httptest.NewRequest(http.MethodPost, "/rest/createPlaylist", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req = withContextUser(req, user)
	rec := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Playlist struct {
				SongCount int `json:"songCount"`
			} `json:"playlist"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding response: %v\nbody: %s", err, rec.Body.String())
	}
	if payload.SubsonicResponse.Playlist.SongCount != 2 {
		t.Errorf("songCount = %d, want 2", payload.SubsonicResponse.Playlist.SongCount)
	}
}

func TestCreatePlaylistHandler_MissingNameAndID(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?u=alice")
	rec := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestCreatePlaylistHandler_ReplacesTracksWhenGivenExistingID(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	trackA := seedArtistAlbumTrack(t, queries, "Track A")
	trackB := seedArtistAlbumTrack(t, queries, "Track B")

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: user.ID})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}
	if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{
		PlaylistID: pl.ID, TrackID: trackA.ID, Position: 0,
	}); err != nil {
		t.Fatalf("seeding playlist track: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?u=alice&playlistId="+pl.ID.String()+"&songId="+trackB.ID.String())
	rec := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	tracks, err := queries.ListPlaylistTracks(t.Context(), pl.ID)
	if err != nil {
		t.Fatalf("ListPlaylistTracks: %v", err)
	}
	if len(tracks) != 1 || tracks[0].TrackID != trackB.ID {
		t.Errorf("playlist tracks = %+v, want exactly [trackB] (old tracks must be cleared)", tracks)
	}
}

func TestCreatePlaylistHandler_CannotReplaceAnotherUsersPlaylist(t *testing.T) {
	queries := testQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "mallory", "pw")

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Alice's Mix", OwnerID: owner.ID})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?u=mallory&playlistId="+pl.ID.String())
	rec := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestGetPlaylistsHandler_OnlyReturnsCallersPlaylists(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "bob", "pw")

	if _, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Alice's", OwnerID: alice.ID}); err != nil {
		t.Fatalf("seeding: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getPlaylists?u=bob&f=json")
	rec := httptest.NewRecorder()
	h.GetPlaylistsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Playlists struct {
				Playlist []map[string]any `json:"playlist"`
			} `json:"playlists"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if len(payload.SubsonicResponse.Playlists.Playlist) != 0 {
		t.Errorf("bob sees %d playlists, want 0 (alice's playlist must not leak)", len(payload.SubsonicResponse.Playlists.Playlist))
	}
}

func TestGetPlaylistHandler_OwnerCanReadPrivate(t *testing.T) {
	queries := testQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track A")

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Private Mix", OwnerID: owner.ID, Public: false})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}
	if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{PlaylistID: pl.ID, TrackID: track.ID, Position: 0}); err != nil {
		t.Fatalf("seeding playlist track: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getPlaylist?u=alice&id="+pl.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetPlaylistHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestGetPlaylistHandler_StrangerCannotReadPrivate(t *testing.T) {
	queries := testQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "mallory", "pw")

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Private Mix", OwnerID: owner.ID, Public: false})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getPlaylist?u=mallory&id="+pl.ID.String())
	rec := httptest.NewRecorder()
	h.GetPlaylistHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestGetPlaylistHandler_StrangerCanReadPublic(t *testing.T) {
	queries := testQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "bob", "pw")

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Public Mix", OwnerID: owner.ID, Public: true})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getPlaylist?u=bob&id="+pl.ID.String())
	rec := httptest.NewRecorder()
	h.GetPlaylistHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestGetPlaylistHandler_ComputesTotalDurationFromTracks(t *testing.T) {
	queries := testQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	trackA := seedArtistAlbumTrack(t, queries, "Track A") // 180s, from the shared helper
	trackB := seedArtistAlbumTrack(t, queries, "Track B") // 180s

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: owner.ID, Public: true})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}
	for i, tr := range []sqlc.Track{trackA, trackB} {
		if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{
			PlaylistID: pl.ID, TrackID: tr.ID, Position: int32(i),
		}); err != nil {
			t.Fatalf("seeding playlist track: %v", err)
		}
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getPlaylist?u=alice&id="+pl.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetPlaylistHandler(rec, req)

	var payload struct {
		SubsonicResponse struct {
			Playlist struct {
				SongCount int `json:"songCount"`
				Duration  int `json:"duration"`
			} `json:"playlist"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if payload.SubsonicResponse.Playlist.SongCount != 2 {
		t.Errorf("songCount = %d, want 2", payload.SubsonicResponse.Playlist.SongCount)
	}
	if payload.SubsonicResponse.Playlist.Duration != 360 {
		t.Errorf("duration = %d, want 360 (180+180)", payload.SubsonicResponse.Playlist.Duration)
	}
}

func TestDeletePlaylistHandler_OnlyOwnerCanDelete(t *testing.T) {
	queries := testQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "mallory", "pw")

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: owner.ID})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}

	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/deletePlaylist?u=mallory&id="+pl.ID.String())
	rec := httptest.NewRecorder()
	h.DeletePlaylistHandler(rec, req)
	assertErrorResponse(t, rec, rest.CodeNotAuthorized)

	if _, err := queries.GetPlaylist(t.Context(), pl.ID); err != nil {
		t.Fatal("playlist was deleted despite a forbidden request")
	}

	req2 := handlerRequest(t, queries, http.MethodGet, "/rest/deletePlaylist?u=alice&id="+pl.ID.String())
	rec2 := httptest.NewRecorder()
	h.DeletePlaylistHandler(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("owner delete: status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	if _, err := queries.GetPlaylist(t.Context(), pl.ID); err == nil {
		t.Error("playlist still exists after owner deleted it")
	}
}

func TestUpdatePlaylistHandler_RenameAndVisibility(t *testing.T) {
	queries := testQueries(t)
	owner := seedUser(t, queries, "alice", "pw")

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Old Name", OwnerID: owner.ID, Public: false})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/updatePlaylist?u=alice&playlistId="+pl.ID.String()+"&name=New+Name&public=true")
	rec := httptest.NewRecorder()
	h.UpdatePlaylistHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	updated, err := queries.GetPlaylist(t.Context(), pl.ID)
	if err != nil {
		t.Fatalf("GetPlaylist: %v", err)
	}
	if updated.Name != "New Name" {
		t.Errorf("name = %q, want %q", updated.Name, "New Name")
	}
	if !updated.Public {
		t.Error("public = false, want true")
	}
}

func TestUpdatePlaylistHandler_AddAndRemoveTracks(t *testing.T) {
	queries := testQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	trackA := seedArtistAlbumTrack(t, queries, "Track A")
	trackB := seedArtistAlbumTrack(t, queries, "Track B")
	trackC := seedArtistAlbumTrack(t, queries, "Track C")

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: owner.ID})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}
	for i, tr := range []sqlc.Track{trackA, trackB} {
		if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{
			PlaylistID: pl.ID, TrackID: tr.ID, Position: int32(i),
		}); err != nil {
			t.Fatalf("seeding playlist track: %v", err)
		}
	}

	h := &Handler{Queries: queries}
	// Remove trackA (position 0), add trackC.
	req := handlerRequest(t, queries, http.MethodGet, "/rest/updatePlaylist?u=alice&playlistId="+pl.ID.String()+"&songIndexToRemove=0&songIdToAdd="+trackC.ID.String())
	rec := httptest.NewRecorder()
	h.UpdatePlaylistHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	tracks, err := queries.ListPlaylistTracks(t.Context(), pl.ID)
	if err != nil {
		t.Fatalf("ListPlaylistTracks: %v", err)
	}
	got := make(map[string]bool, len(tracks))
	for _, tr := range tracks {
		got[tr.TrackID.String()] = true
	}
	if got[trackA.ID.String()] {
		t.Error("trackA should have been removed")
	}
	if !got[trackB.ID.String()] {
		t.Error("trackB should still be present")
	}
	if !got[trackC.ID.String()] {
		t.Error("trackC should have been added")
	}
}

func TestUpdatePlaylistHandler_ForbiddenForNonOwner(t *testing.T) {
	queries := testQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "mallory", "pw")

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: owner.ID})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/updatePlaylist?u=mallory&playlistId="+pl.ID.String()+"&name=Hijacked")
	rec := httptest.NewRecorder()
	h.UpdatePlaylistHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)

	unchanged, err := queries.GetPlaylist(t.Context(), pl.ID)
	if err != nil {
		t.Fatalf("GetPlaylist: %v", err)
	}
	if unchanged.Name != "Mix" {
		t.Errorf("name = %q, want unchanged %q", unchanged.Name, "Mix")
	}
}

func testPoolAndQueries(t *testing.T) (*pgxpool.Pool, *sqlc.Queries) {
	t.Helper()

	dbURL := os.Getenv("SONORA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("SONORA_TEST_DATABASE_URL not set, skipping test that needs postgres")
	}

	pool, err := pgxpool.New(t.Context(), dbURL)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(t.Context(), "TRUNCATE tracks, albums, artists, users, starred_items, ratings CASCADE"); err != nil {
		t.Fatalf("truncating tables: %v", err)
	}

	return pool, sqlc.New(pool)
}

func setPlaylistUpdatedAt(t *testing.T, pool *pgxpool.Pool, id pgtype.UUID, ts time.Time) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE playlists SET updated_at = $2 WHERE id = $1", id, ts); err != nil {
		t.Fatalf("setting playlist updated_at: %v", err)
	}
}

func TestUpdatePlaylistHandler_BumpsChangedOnAddAndRemove(t *testing.T) {
	pool, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	trackA := seedArtistAlbumTrack(t, queries, "Track A")
	trackB := seedArtistAlbumTrack(t, queries, "Track B")
	oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: owner.ID})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}
	if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{
		PlaylistID: pl.ID, TrackID: trackA.ID, Position: 0,
	}); err != nil {
		t.Fatalf("seeding playlist track: %v", err)
	}

	h := &Handler{Queries: queries}

	// Add
	setPlaylistUpdatedAt(t, pool, pl.ID, oldTime)
	req := handlerRequest(t, queries, http.MethodGet, "/rest/updatePlaylist?u=alice&playlistId="+pl.ID.String()+"&songIdToAdd="+trackB.ID.String())
	rec := httptest.NewRecorder()
	h.UpdatePlaylistHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("add status = %d, body = %s", rec.Code, rec.Body.String())
	}
	afterAdd, err := queries.GetPlaylist(t.Context(), pl.ID)
	if err != nil {
		t.Fatalf("GetPlaylist after add: %v", err)
	}
	if !afterAdd.UpdatedAt.Time.After(oldTime) {
		t.Errorf("updated_at after add = %v, want after %v", afterAdd.UpdatedAt.Time, oldTime)
	}

	// Remove
	setPlaylistUpdatedAt(t, pool, pl.ID, oldTime)
	req2 := handlerRequest(t, queries, http.MethodGet, "/rest/updatePlaylist?u=alice&playlistId="+pl.ID.String()+"&songIndexToRemove=0")
	rec2 := httptest.NewRecorder()
	h.UpdatePlaylistHandler(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("remove status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	afterRemove, err := queries.GetPlaylist(t.Context(), pl.ID)
	if err != nil {
		t.Fatalf("GetPlaylist after remove: %v", err)
	}
	if !afterRemove.UpdatedAt.Time.After(oldTime) {
		t.Errorf("updated_at after remove = %v, want after %v", afterRemove.UpdatedAt.Time, oldTime)
	}
}

func TestCreatePlaylistHandler_ReplaceBumpsChangedAndReturnsFreshValue(t *testing.T) {
	pool, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	trackA := seedArtistAlbumTrack(t, queries, "Track A")
	trackB := seedArtistAlbumTrack(t, queries, "Track B")
	oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: owner.ID})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}
	if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{
		PlaylistID: pl.ID, TrackID: trackA.ID, Position: 0,
	}); err != nil {
		t.Fatalf("seeding playlist track: %v", err)
	}
	setPlaylistUpdatedAt(t, pool, pl.ID, oldTime)

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?u=alice&playlistId="+pl.ID.String()+"&songId="+trackB.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Playlist struct {
				Changed time.Time `json:"changed"`
			} `json:"playlist"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding response: %v\nbody: %s", err, rec.Body.String())
	}
	if !payload.SubsonicResponse.Playlist.Changed.After(oldTime) {
		t.Errorf("response changed = %v, want after %v", payload.SubsonicResponse.Playlist.Changed, oldTime)
	}

	updated, err := queries.GetPlaylist(t.Context(), pl.ID)
	if err != nil {
		t.Fatalf("GetPlaylist: %v", err)
	}
	if !updated.UpdatedAt.Time.After(oldTime) {
		t.Errorf("DB updated_at = %v, want after %v", updated.UpdatedAt.Time, oldTime)
	}
}

func TestCreatePlaylistHandler_InvalidSongIDLeavesExistingPlaylistIntact(t *testing.T) {
	pool, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	trackA := seedArtistAlbumTrack(t, queries, "Track A")
	oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: owner.ID})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}
	if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{
		PlaylistID: pl.ID, TrackID: trackA.ID, Position: 0,
	}); err != nil {
		t.Fatalf("seeding playlist track: %v", err)
	}
	setPlaylistUpdatedAt(t, pool, pl.ID, oldTime)

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?u=alice&playlistId="+pl.ID.String()+"&songId="+trackA.ID.String()+"&songId=not-a-uuid")
	rec := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec, req)
	assertErrorResponse(t, rec, rest.CodeGeneric)

	tracks, err := queries.ListPlaylistTracks(t.Context(), pl.ID)
	if err != nil {
		t.Fatalf("ListPlaylistTracks: %v", err)
	}
	if len(tracks) != 1 || tracks[0].TrackID != trackA.ID {
		t.Errorf("tracks = %+v, want [trackA] preserved", tracks)
	}
	unchanged, err := queries.GetPlaylist(t.Context(), pl.ID)
	if err != nil {
		t.Fatalf("GetPlaylist: %v", err)
	}
	if !unchanged.UpdatedAt.Time.Equal(oldTime) {
		t.Errorf("updated_at = %v, want unchanged %v", unchanged.UpdatedAt.Time, oldTime)
	}
}

func TestCreatePlaylistHandler_UnknownSongIDLeavesExistingPlaylistIntact(t *testing.T) {
	pool, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	a := seedArtistAlbumTrack(t, queries, "Track A")
	b := seedArtistAlbumTrack(t, queries, "Track B")
	c := seedArtistAlbumTrack(t, queries, "Track C")
	oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	pl := seedPlaylistWithTracks(t, queries, owner.ID, "Mix", a, b)
	setPlaylistUpdatedAt(t, pool, pl.ID, oldTime)

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?u=alice&playlistId="+pl.ID.String()+"&songId="+c.ID.String()+"&songId=00000000-0000-0000-0000-000000000001")
	rec := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec, req)
	assertErrorResponse(t, rec, rest.CodeDataNotFound)

	_, ids := getPlaylistEntryIDs(t, h, queries, pl.ID)
	assertTrackOrder(t, ids, a, b)
	unchanged, err := queries.GetPlaylist(t.Context(), pl.ID)
	if err != nil {
		t.Fatalf("GetPlaylist: %v", err)
	}
	if !unchanged.UpdatedAt.Time.Equal(oldTime) {
		t.Errorf("updated_at = %v, want unchanged %v", unchanged.UpdatedAt.Time, oldTime)
	}
}

func TestCreatePlaylistHandler_ByNameWithUnknownSongCreatesNothing(t *testing.T) {
	_, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	a := seedArtistAlbumTrack(t, queries, "Track A")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?u=alice&name=Mix&songId="+a.ID.String()+"&songId=00000000-0000-0000-0000-000000000001")
	rec := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec, req)
	assertErrorResponse(t, rec, rest.CodeDataNotFound)

	playlists, err := queries.ListPlaylistsByOwner(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("ListPlaylistsByOwner: %v", err)
	}
	if len(playlists) != 0 {
		t.Errorf("got %d playlists, want none", len(playlists))
	}
}

func TestUpdatePlaylist_OmittedMetadataKeepsStoredValues(t *testing.T) {
	_, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: owner.ID, Public: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := queries.UpdatePlaylist(t.Context(), sqlc.UpdatePlaylistParams{ID: pl.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Mix" || !got.Public {
		t.Errorf("got name %q public %v, want Mix true", got.Name, got.Public)
	}
}

func TestDeleteTrackByPath_BumpsContainingPlaylistChanged(t *testing.T) {
	pool, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Doomed Track")
	otherTrack := seedArtistAlbumTrack(t, queries, "Other Track")
	oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

	containing, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Containing", OwnerID: owner.ID})
	if err != nil {
		t.Fatalf("seeding containing playlist: %v", err)
	}
	if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{
		PlaylistID: containing.ID, TrackID: track.ID, Position: 0,
	}); err != nil {
		t.Fatalf("seeding playlist track: %v", err)
	}
	unrelated, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Unrelated", OwnerID: owner.ID})
	if err != nil {
		t.Fatalf("seeding unrelated playlist: %v", err)
	}
	if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{
		PlaylistID: unrelated.ID, TrackID: otherTrack.ID, Position: 0,
	}); err != nil {
		t.Fatalf("seeding unrelated playlist track: %v", err)
	}

	setPlaylistUpdatedAt(t, pool, containing.ID, oldTime)
	setPlaylistUpdatedAt(t, pool, unrelated.ID, oldTime)

	albumID, err := queries.DeleteTrackByPath(t.Context(), track.Path)
	if err != nil {
		t.Fatalf("DeleteTrackByPath: %v", err)
	}
	if albumID != track.AlbumID {
		t.Errorf("albumID = %v, want %v", albumID, track.AlbumID)
	}

	gotContaining, err := queries.GetPlaylist(t.Context(), containing.ID)
	if err != nil {
		t.Fatalf("GetPlaylist(containing): %v", err)
	}
	if !gotContaining.UpdatedAt.Time.After(oldTime) {
		t.Errorf("containing playlist updated_at = %v, want after %v", gotContaining.UpdatedAt.Time, oldTime)
	}

	gotUnrelated, err := queries.GetPlaylist(t.Context(), unrelated.ID)
	if err != nil {
		t.Fatalf("GetPlaylist(unrelated): %v", err)
	}
	if !gotUnrelated.UpdatedAt.Time.Equal(oldTime) {
		t.Errorf("unrelated playlist updated_at = %v, want unchanged %v", gotUnrelated.UpdatedAt.Time, oldTime)
	}

	_, err = queries.DeleteTrackByPath(t.Context(), "/does/not/exist.flac")
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("DeleteTrackByPath(missing) err = %v, want pgx.ErrNoRows", err)
	}
}

func TestReplacePlaylistTracks_ShrinksGrowsAndKeepsOrder(t *testing.T) {
	_, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	a := seedArtistAlbumTrack(t, queries, "Track A").ID
	b := seedArtistAlbumTrack(t, queries, "Track B").ID
	c := seedArtistAlbumTrack(t, queries, "Track C").ID
	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: owner.ID})
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range [][]pgtype.UUID{{a, b, c}, {c, a}, {b, b, a, c}, {}} {
		if _, err := queries.ReplacePlaylistTracks(t.Context(), sqlc.ReplacePlaylistTracksParams{PlaylistID: pl.ID, TrackIds: want}); err != nil {
			t.Fatalf("ReplacePlaylistTracks: %v", err)
		}
		rows, err := queries.ListPlaylistTracks(t.Context(), pl.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != len(want) {
			t.Fatalf("got %d tracks, want %d", len(rows), len(want))
		}
		for i, row := range rows {
			if row.TrackID != want[i] {
				t.Errorf("row %d = %v, want %v", i, row.TrackID, want[i])
			}
		}
	}
}

func seedPlaylistWithTracks(t *testing.T, queries *sqlc.Queries, ownerID pgtype.UUID, name string, tracks ...sqlc.Track) sqlc.Playlist {
	t.Helper()
	pl, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: name, OwnerID: ownerID})
	if err != nil {
		t.Fatalf("seeding playlist: %v", err)
	}
	for i, tr := range tracks {
		if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{
			PlaylistID: pl.ID, TrackID: tr.ID, Position: int32(i),
		}); err != nil {
			t.Fatalf("seeding playlist track %d: %v", i, err)
		}
	}
	return pl
}

func getPlaylistEntryIDs(t *testing.T, h *Handler, queries *sqlc.Queries, plID pgtype.UUID) (int, []string) {
	t.Helper()
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getPlaylist?u=alice&id="+plID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetPlaylistHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("getPlaylist status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		SubsonicResponse struct {
			Playlist struct {
				SongCount int `json:"songCount"`
				Entry     []struct {
					ID string `json:"id"`
				} `json:"entry"`
			} `json:"playlist"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getPlaylist JSON: %v\nbody: %s", err, rec.Body.String())
	}
	ids := make([]string, len(payload.SubsonicResponse.Playlist.Entry))
	for i, e := range payload.SubsonicResponse.Playlist.Entry {
		ids[i] = e.ID
	}
	return payload.SubsonicResponse.Playlist.SongCount, ids
}

func assertTrackOrder(t *testing.T, got []string, want ...sqlc.Track) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d tracks (%v), want %d", len(got), got, len(want))
	}
	for i, w := range want {
		if got[i] != w.ID.String() {
			t.Errorf("track[%d] = %s, want %s (%s)", i, got[i], w.ID.String(), w.Title)
		}
	}
}

func TestUpdatePlaylistHandler_GappedPlaylistRemoveAndAdd(t *testing.T) {
	_, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	a := seedArtistAlbumTrack(t, queries, "A")
	b := seedArtistAlbumTrack(t, queries, "B")
	c := seedArtistAlbumTrack(t, queries, "C")
	d := seedArtistAlbumTrack(t, queries, "D")
	e := seedArtistAlbumTrack(t, queries, "E")
	f := seedArtistAlbumTrack(t, queries, "F")

	pl := seedPlaylistWithTracks(t, queries, owner.ID, "Mix", a, b, c, d)
	if _, err := queries.DeleteTrackByPath(t.Context(), b.Path); err != nil {
		t.Fatalf("DeleteTrackByPath(B): %v", err)
	}

	h := &Handler{Queries: queries}

	songCount, ids := getPlaylistEntryIDs(t, h, queries, pl.ID)
	if songCount != 3 {
		t.Errorf("getPlaylist songCount = %d, want 3", songCount)
	}
	assertTrackOrder(t, ids, a, c, d)

	listReq := handlerRequest(t, queries, http.MethodGet, "/rest/getPlaylists?u=alice&f=json")
	listRec := httptest.NewRecorder()
	h.GetPlaylistsHandler(listRec, listReq)
	var listPayload struct {
		SubsonicResponse struct {
			Playlists struct {
				Playlist []struct {
					ID        string `json:"id"`
					SongCount int    `json:"songCount"`
				} `json:"playlist"`
			} `json:"playlists"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listPayload); err != nil {
		t.Fatalf("decoding getPlaylists JSON: %v", err)
	}
	if len(listPayload.SubsonicResponse.Playlists.Playlist) != 1 || listPayload.SubsonicResponse.Playlists.Playlist[0].SongCount != 3 {
		t.Errorf("getPlaylists = %+v, want 1 playlist with songCount 3", listPayload.SubsonicResponse.Playlists.Playlist)
	}

	// Remove ordinal 1 (C, not D).
	rmReq := handlerRequest(t, queries, http.MethodGet, "/rest/updatePlaylist?u=alice&playlistId="+pl.ID.String()+"&songIndexToRemove=1")
	rmRec := httptest.NewRecorder()
	h.UpdatePlaylistHandler(rmRec, rmReq)
	if rmRec.Code != http.StatusOK {
		t.Fatalf("remove status = %d, body = %s", rmRec.Code, rmRec.Body.String())
	}
	_, ids = getPlaylistEntryIDs(t, h, queries, pl.ID)
	assertTrackOrder(t, ids, a, d)

	// Append E, F.
	addReq := handlerRequest(t, queries, http.MethodGet, "/rest/updatePlaylist?u=alice&playlistId="+pl.ID.String()+"&songIdToAdd="+e.ID.String()+"&songIdToAdd="+f.ID.String())
	addRec := httptest.NewRecorder()
	h.UpdatePlaylistHandler(addRec, addReq)
	if addRec.Code != http.StatusOK {
		t.Fatalf("add status = %d, body = %s", addRec.Code, addRec.Body.String())
	}
	_, ids = getPlaylistEntryIDs(t, h, queries, pl.ID)
	assertTrackOrder(t, ids, a, d, e, f)

	// Fresh gapped playlist where add runs first (used to collide with PK).
	g := seedArtistAlbumTrack(t, queries, "G")
	hTrack := seedArtistAlbumTrack(t, queries, "H")
	iTrack := seedArtistAlbumTrack(t, queries, "I")
	pl2 := seedPlaylistWithTracks(t, queries, owner.ID, "Gapped Add First", g, hTrack, iTrack)
	if _, err := queries.DeleteTrackByPath(t.Context(), hTrack.Path); err != nil {
		t.Fatalf("DeleteTrackByPath(H): %v", err)
	}
	addFirstReq := handlerRequest(t, queries, http.MethodGet, "/rest/updatePlaylist?u=alice&playlistId="+pl2.ID.String()+"&songIdToAdd="+e.ID.String())
	addFirstRec := httptest.NewRecorder()
	h.UpdatePlaylistHandler(addFirstRec, addFirstReq)
	if addFirstRec.Code != http.StatusOK {
		t.Fatalf("add-first status = %d, body = %s", addFirstRec.Code, addFirstRec.Body.String())
	}
	_, ids = getPlaylistEntryIDs(t, h, queries, pl2.ID)
	assertTrackOrder(t, ids, g, iTrack, e)
}

func TestUpdatePlaylistHandler_CombinedRemoveAndAddWithDuplicateAndOutOfRange(t *testing.T) {
	_, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	a := seedArtistAlbumTrack(t, queries, "A")
	b := seedArtistAlbumTrack(t, queries, "B")
	c := seedArtistAlbumTrack(t, queries, "C")
	d := seedArtistAlbumTrack(t, queries, "D")
	e := seedArtistAlbumTrack(t, queries, "E")
	f := seedArtistAlbumTrack(t, queries, "F")

	pl := seedPlaylistWithTracks(t, queries, owner.ID, "Mix", a, b, c, d)
	if _, err := queries.DeleteTrackByPath(t.Context(), b.Path); err != nil {
		t.Fatalf("DeleteTrackByPath(B): %v", err)
	}
	// Remaining ordinals: 0=A, 1=C, 2=D. Remove 0 (twice), 2, and out-of-range 99; add E, F.
	h := &Handler{Queries: queries}
	q := url.Values{
		"u":                 {"alice"},
		"playlistId":        {pl.ID.String()},
		"songIndexToRemove": {"0", "0", "2", "99", "-1"},
		"songIdToAdd":       {e.ID.String(), f.ID.String()},
	}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/updatePlaylist?"+q.Encode())
	rec := httptest.NewRecorder()
	h.UpdatePlaylistHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	_, ids := getPlaylistEntryIDs(t, h, queries, pl.ID)
	assertTrackOrder(t, ids, c, e, f)
}

func TestUpdatePlaylistHandler_ErrorsLeavePlaylistUnchanged(t *testing.T) {
	_, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	a := seedArtistAlbumTrack(t, queries, "A")
	b := seedArtistAlbumTrack(t, queries, "B")
	pl := seedPlaylistWithTracks(t, queries, owner.ID, "Original", a, b)
	h := &Handler{Queries: queries}

	cases := []struct {
		name     string
		query    url.Values
		wantCode int
	}{
		{
			name: "unknown songIdToAdd",
			query: url.Values{
				"u":                 {"alice"},
				"playlistId":        {pl.ID.String()},
				"name":              {"Renamed"},
				"songIndexToRemove": {"0"},
				"songIdToAdd":       {a.ID.String(), "00000000-0000-0000-0000-000000000001"},
			},
			wantCode: rest.CodeDataNotFound,
		},
		{
			name: "invalid songIdToAdd",
			query: url.Values{
				"u":                 {"alice"},
				"playlistId":        {pl.ID.String()},
				"name":              {"Renamed"},
				"songIndexToRemove": {"0"},
				"songIdToAdd":       {"not-a-uuid"},
			},
			wantCode: rest.CodeGeneric,
		},
		{
			name: "invalid songIndexToRemove",
			query: url.Values{
				"u":                 {"alice"},
				"playlistId":        {pl.ID.String()},
				"name":              {"Renamed"},
				"songIndexToRemove": {"0", "99999999999999999999"},
				"songIdToAdd":       {a.ID.String()},
			},
			wantCode: rest.CodeGeneric,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := handlerRequest(t, queries, http.MethodGet, "/rest/updatePlaylist?"+tc.query.Encode())
			rec := httptest.NewRecorder()
			h.UpdatePlaylistHandler(rec, req)
			assertErrorResponse(t, rec, tc.wantCode)

			got, err := queries.GetPlaylist(t.Context(), pl.ID)
			if err != nil {
				t.Fatalf("GetPlaylist: %v", err)
			}
			if got.Name != "Original" {
				t.Errorf("name = %q, want unchanged %q", got.Name, "Original")
			}
			_, ids := getPlaylistEntryIDs(t, h, queries, pl.ID)
			assertTrackOrder(t, ids, a, b)
		})
	}
}

func TestCreatePlaylistHandler_ReplacesGappedPlaylist(t *testing.T) {
	_, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	a := seedArtistAlbumTrack(t, queries, "A")
	b := seedArtistAlbumTrack(t, queries, "B")
	c := seedArtistAlbumTrack(t, queries, "C")
	d := seedArtistAlbumTrack(t, queries, "D")
	e := seedArtistAlbumTrack(t, queries, "E")

	pl := seedPlaylistWithTracks(t, queries, owner.ID, "Mix", a, b, c)
	if _, err := queries.DeleteTrackByPath(t.Context(), b.Path); err != nil {
		t.Fatalf("DeleteTrackByPath(B): %v", err)
	}
	h := &Handler{Queries: queries}

	// Shorter than before.
	shorter := url.Values{"u": {"alice"}, "playlistId": {pl.ID.String()}, "songId": {d.ID.String()}}
	rec := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec, handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?"+shorter.Encode()))
	if rec.Code != http.StatusOK {
		t.Fatalf("shorter status = %d, body = %s", rec.Code, rec.Body.String())
	}
	_, ids := getPlaylistEntryIDs(t, h, queries, pl.ID)
	assertTrackOrder(t, ids, d)

	// Re-gap and replace with longer list.
	pl2 := seedPlaylistWithTracks(t, queries, owner.ID, "Mix2", a, c)
	if _, err := queries.DeleteTrackByPath(t.Context(), a.Path); err != nil {
		t.Fatalf("DeleteTrackByPath(A): %v", err)
	}
	longer := url.Values{"u": {"alice"}, "playlistId": {pl2.ID.String()}, "songId": {e.ID.String(), d.ID.String(), c.ID.String()}}
	rec2 := httptest.NewRecorder()
	h.CreatePlaylistHandler(rec2, handlerRequest(t, queries, http.MethodGet, "/rest/createPlaylist?"+longer.Encode()))
	if rec2.Code != http.StatusOK {
		t.Fatalf("longer status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	_, ids = getPlaylistEntryIDs(t, h, queries, pl2.ID)
	assertTrackOrder(t, ids, e, d, c)
}

func TestReplacePlaylistTracks_ConcurrentReplacementsDoNotMerge(t *testing.T) {
	pool, queries := testPoolAndQueries(t)
	owner := seedUser(t, queries, "alice", "pw")
	a := seedArtistAlbumTrack(t, queries, "A")
	b := seedArtistAlbumTrack(t, queries, "B")
	c := seedArtistAlbumTrack(t, queries, "C")
	old := seedArtistAlbumTrack(t, queries, "Old")

	for name, initial := range map[string][]sqlc.Track{"empty": nil, "with songs": {old}} {
		t.Run(name, func(t *testing.T) {
			pl := seedPlaylistWithTracks(t, queries, owner.ID, "Mix", initial...)
			tx, err := pool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(t.Context()) }()
			if _, err := queries.WithTx(tx).ReplacePlaylistTracks(t.Context(), sqlc.ReplacePlaylistTracksParams{
				PlaylistID: pl.ID, TrackIds: []pgtype.UUID{a.ID, b.ID},
			}); err != nil {
				t.Fatalf("first replacement: %v", err)
			}

			second := make(chan error, 1)
			go func() {
				_, err := queries.ReplacePlaylistTracks(t.Context(), sqlc.ReplacePlaylistTracksParams{
					PlaylistID: pl.ID, TrackIds: []pgtype.UUID{c.ID},
				})
				second <- err
			}()
			waitForBlockedQuery(t, pool)
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := <-second; err == nil {
				t.Error("second replacement succeeded, want a conflict")
			}

			rows, err := queries.ListPlaylistTracks(t.Context(), pl.ID)
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]string, len(rows))
			for i, row := range rows {
				ids[i] = row.TrackID.String()
			}
			assertTrackOrder(t, ids, a, b)
		})
	}
}

func waitForBlockedQuery(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var blocked bool
		if err := pool.QueryRow(t.Context(), `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0
		)`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the concurrent query never blocked")
}
