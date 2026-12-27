package subsonic

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

func testPool(t *testing.T) *pgxpool.Pool {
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
	return pool
}

func testScrobbleEnv(t *testing.T) (*pgxpool.Pool, *sqlc.Queries, *Handler) {
	t.Helper()
	queries := testQueries(t)
	pool := testPool(t)
	return pool, queries, &Handler{DB: pool, Queries: queries}
}

func TestScrobbleHandler_IncrementsPlayCount(t *testing.T) {
	pool, queries, h := testScrobbleEnv(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track One")

	req := handlerRequest(t, queries, http.MethodGet, "/rest/scrobble?u=alice&c=TestPlayer&id="+track.ID.String())
	rec := httptest.NewRecorder()
	h.ScrobbleHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	updated, err := queries.GetTrack(t.Context(), track.ID)
	if err != nil {
		t.Fatalf("GetTrack: %v", err)
	}
	if updated.PlayCount != 1 {
		t.Errorf("play_count = %d, want 1", updated.PlayCount)
	}
	if !updated.LastPlayedAt.Valid {
		t.Error("last_played_at was not set")
	}

	var count int
	var client pgtype.Text
	var title string
	if err := pool.QueryRow(t.Context(), "SELECT COUNT(*), MAX(title), MAX(client) FROM play_events").Scan(&count, &title, &client); err != nil {
		t.Fatalf("querying play_events: %v", err)
	}
	if count != 1 {
		t.Fatalf("play_events count = %d, want 1", count)
	}
	if title != "Track One" {
		t.Errorf("title = %q, want %q", title, "Track One")
	}
	if !client.Valid || client.String != "TestPlayer" {
		t.Errorf("client = %v, want %q", client, "TestPlayer")
	}
}

func TestScrobbleHandler_DedupsDuplicateScrobble(t *testing.T) {
	pool, queries, h := testScrobbleEnv(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track One")

	playedAt := time.Date(2026, time.May, 10, 14, 30, 0, 0, time.UTC)
	url := "/rest/scrobble?u=alice&c=Loom&id=" + track.ID.String() + "&time=" + strconv.FormatInt(playedAt.UnixMilli(), 10)

	for range 2 {
		req := handlerRequest(t, queries, http.MethodGet, url)
		rec := httptest.NewRecorder()
		h.ScrobbleHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
	}

	var count int
	if err := pool.QueryRow(t.Context(), "SELECT COUNT(*) FROM play_events").Scan(&count); err != nil {
		t.Fatalf("querying play_events: %v", err)
	}
	if count != 1 {
		t.Fatalf("play_events count = %d, want 1 after duplicate scrobble", count)
	}

	updated, err := queries.GetTrack(t.Context(), track.ID)
	if err != nil {
		t.Fatalf("GetTrack: %v", err)
	}
	if updated.PlayCount != 1 {
		t.Errorf("play_count = %d, want 1 after duplicate scrobble", updated.PlayCount)
	}
}

func TestScrobbleHandler_MultipleIDs(t *testing.T) {
	pool, queries, h := testScrobbleEnv(t)
	user := seedUser(t, queries, "alice", "pw")
	track1 := seedArtistAlbumTrack(t, queries, "Track One")
	track2 := seedArtistAlbumTrack(t, queries, "Track Two")

	t1 := time.Date(2026, time.June, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, time.June, 1, 10, 5, 0, 0, time.UTC)
	url := "/rest/scrobble?u=alice&c=Feishin" +
		"&id=" + track1.ID.String() +
		"&id=" + track2.ID.String() +
		"&time=" + strconv.FormatInt(t1.UnixMilli(), 10) +
		"&time=" + strconv.FormatInt(t2.UnixMilli(), 10)

	req := handlerRequest(t, queries, http.MethodGet, url)
	rec := httptest.NewRecorder()
	h.ScrobbleHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	totals, err := queries.ListeningTotalsForUser(t.Context(), sqlc.ListeningTotalsForUserParams{
		UserID:   user.ID,
		FromTime: pgtype.Timestamptz{Time: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), Valid: true},
		ToTime:   pgtype.Timestamptz{Time: time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC), Valid: true},
	})
	if err != nil {
		t.Fatalf("ListeningTotalsForUser: %v", err)
	}
	if totals.PlayCount != 2 {
		t.Errorf("play_count = %d, want 2", totals.PlayCount)
	}
	if totals.DistinctTracks != 2 {
		t.Errorf("distinct_tracks = %d, want 2", totals.DistinctTracks)
	}

	for _, tc := range []struct {
		trackID pgtype.UUID
		want    time.Time
	}{
		{track1.ID, t1},
		{track2.ID, t2},
	} {
		var got time.Time
		if err := pool.QueryRow(t.Context(), "SELECT played_at FROM play_events WHERE track_id = $1", tc.trackID).Scan(&got); err != nil {
			t.Fatalf("querying play_event for %s: %v", tc.trackID, err)
		}
		if !got.Equal(tc.want) {
			t.Errorf("track %s played_at = %v, want %v", tc.trackID, got, tc.want)
		}
	}
}

func TestScrobbleHandler_OmittedTimeUsesNow(t *testing.T) {
	pool, queries, h := testScrobbleEnv(t)
	seedUser(t, queries, "alice", "pw")
	track1 := seedArtistAlbumTrack(t, queries, "Track One")
	track2 := seedArtistAlbumTrack(t, queries, "Track Two")

	t1 := time.Date(2026, time.June, 1, 10, 0, 0, 0, time.UTC)
	url := "/rest/scrobble?u=alice&c=Feishin" +
		"&id=" + track1.ID.String() +
		"&id=" + track2.ID.String() +
		"&time=" + strconv.FormatInt(t1.UnixMilli(), 10)

	before := time.Now().UTC().Add(-time.Second)
	req := handlerRequest(t, queries, http.MethodGet, url)
	rec := httptest.NewRecorder()
	h.ScrobbleHandler(rec, req)
	after := time.Now().UTC().Add(time.Second)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var got1, got2 time.Time
	if err := pool.QueryRow(t.Context(), "SELECT played_at FROM play_events WHERE track_id = $1", track1.ID).Scan(&got1); err != nil {
		t.Fatalf("querying track1 play_event: %v", err)
	}
	if err := pool.QueryRow(t.Context(), "SELECT played_at FROM play_events WHERE track_id = $1", track2.ID).Scan(&got2); err != nil {
		t.Fatalf("querying track2 play_event: %v", err)
	}
	if !got1.Equal(t1) {
		t.Errorf("track1 played_at = %v, want %v", got1, t1)
	}
	if got2.Before(before) || got2.After(after) {
		t.Errorf("track2 played_at = %v, want within [%v, %v]", got2, before, after)
	}
}

func TestScrobbleHandler_CompilationAlbumArtist(t *testing.T) {
	_, queries, h := testScrobbleEnv(t)
	user := seedUser(t, queries, "alice", "pw")

	albumArtist, err := queries.CreateArtist(t.Context(), "Various Artists")
	if err != nil {
		t.Fatalf("CreateArtist album artist: %v", err)
	}
	artistA, err := queries.CreateArtist(t.Context(), "Artist A")
	if err != nil {
		t.Fatalf("CreateArtist A: %v", err)
	}
	artistB, err := queries.CreateArtist(t.Context(), "Artist B")
	if err != nil {
		t.Fatalf("CreateArtist B: %v", err)
	}
	album, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{
		Title:    "Compilation Vol 1",
		ArtistID: albumArtist.ID,
	})
	if err != nil {
		t.Fatalf("CreateAlbum: %v", err)
	}
	trackA, err := queries.CreateTrack(t.Context(), sqlc.CreateTrackParams{
		Title:           "Track A",
		AlbumID:         album.ID,
		ArtistID:        artistA.ID,
		DurationSeconds: 180,
		Path:            "/music/comp/a.flac",
		Format:          "flac",
	})
	if err != nil {
		t.Fatalf("CreateTrack A: %v", err)
	}
	trackB, err := queries.CreateTrack(t.Context(), sqlc.CreateTrackParams{
		Title:           "Track B",
		AlbumID:         album.ID,
		ArtistID:        artistB.ID,
		DurationSeconds: 200,
		Path:            "/music/comp/b.flac",
		Format:          "flac",
	})
	if err != nil {
		t.Fatalf("CreateTrack B: %v", err)
	}

	t1 := time.Date(2026, time.August, 1, 12, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, time.August, 1, 12, 4, 0, 0, time.UTC)
	url := "/rest/scrobble?u=alice" +
		"&id=" + trackA.ID.String() + "&time=" + strconv.FormatInt(t1.UnixMilli(), 10) +
		"&id=" + trackB.ID.String() + "&time=" + strconv.FormatInt(t2.UnixMilli(), 10)

	req := handlerRequest(t, queries, http.MethodGet, url)
	rec := httptest.NewRecorder()
	h.ScrobbleHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	from := pgtype.Timestamptz{Time: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), Valid: true}
	to := pgtype.Timestamptz{Time: time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC), Valid: true}

	albums, err := queries.TopAlbumsForUser(t.Context(), sqlc.TopAlbumsForUserParams{
		UserID: user.ID, FromTime: from, ToTime: to, RowLimit: 10,
	})
	if err != nil {
		t.Fatalf("TopAlbumsForUser: %v", err)
	}
	if len(albums) != 1 || albums[0].AlbumName != "Compilation Vol 1" || albums[0].AlbumArtistName != "Various Artists" || albums[0].PlayCount != 2 {
		t.Fatalf("TopAlbums = %+v, want 1 album Compilation Vol 1 by Various Artists with 2 plays", albums)
	}

	artists, err := queries.TopArtistsForUser(t.Context(), sqlc.TopArtistsForUserParams{
		UserID: user.ID, FromTime: from, ToTime: to, RowLimit: 10,
	})
	if err != nil {
		t.Fatalf("TopArtistsForUser: %v", err)
	}
	if len(artists) != 2 || artists[0].ArtistName != "Artist B" || artists[1].ArtistName != "Artist A" {
		t.Fatalf("TopArtists = %+v, want Artist B (200s) then Artist A (180s)", artists)
	}
}

func TestScrobbleHandler_HistorySurvivesTrackDeletion(t *testing.T) {
	pool, queries, h := testScrobbleEnv(t)
	user := seedUser(t, queries, "alice", "pw")
	artist, err := queries.CreateArtist(t.Context(), "The Band")
	if err != nil {
		t.Fatalf("CreateArtist: %v", err)
	}
	album, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{
		Title:    "The Record",
		ArtistID: artist.ID,
	})
	if err != nil {
		t.Fatalf("CreateAlbum: %v", err)
	}
	track, err := queries.CreateTrack(t.Context(), sqlc.CreateTrackParams{
		Title:           "Ephemeral Song",
		AlbumID:         album.ID,
		ArtistID:        artist.ID,
		Genre:           "Indie",
		DurationSeconds: 215,
		Path:            "/music/ephemeral.flac",
		Format:          "flac",
	})
	if err != nil {
		t.Fatalf("CreateTrack: %v", err)
	}

	playedAt := time.Date(2026, time.July, 4, 18, 0, 0, 0, time.UTC)
	url := "/rest/scrobble?u=alice&id=" + track.ID.String() + "&time=" + strconv.FormatInt(playedAt.UnixMilli(), 10)
	req := handlerRequest(t, queries, http.MethodGet, url)
	rec := httptest.NewRecorder()
	h.ScrobbleHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if err := queries.DeleteTrack(t.Context(), track.ID); err != nil {
		t.Fatalf("DeleteTrack: %v", err)
	}

	var trackID pgtype.UUID
	var title, artistName, albumName, albumArtistName string
	var genre pgtype.Text
	var duration int32
	if err := pool.QueryRow(t.Context(),
		"SELECT track_id, title, artist_name, album_name, album_artist_name, genre, duration_seconds FROM play_events WHERE user_id = $1",
		user.ID,
	).Scan(&trackID, &title, &artistName, &albumName, &albumArtistName, &genre, &duration); err != nil {
		t.Fatalf("querying play_events after delete: %v", err)
	}
	if trackID.Valid {
		t.Errorf("track_id = %v, want NULL after track deletion", trackID)
	}
	if title != "Ephemeral Song" || artistName != "The Band" || albumName != "The Record" || albumArtistName != "The Band" || genre.String != "Indie" || duration != 215 {
		t.Errorf("unexpected snapshot: title=%q artist=%q album=%q album_artist=%q genre=%v duration=%d",
			title, artistName, albumName, albumArtistName, genre, duration)
	}
}

// submission=false is how clients report "now playing" without counting it
// as a completed play — Sonora must accept it as a no-op, not an error, and
// must not touch play_count or record a play event.
func TestScrobbleHandler_SubmissionFalseIsNoOp(t *testing.T) {
	pool, queries, h := testScrobbleEnv(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track One")

	req := handlerRequest(t, queries, http.MethodGet, "/rest/scrobble?u=alice&id="+track.ID.String()+"&submission=false")
	rec := httptest.NewRecorder()
	h.ScrobbleHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	updated, err := queries.GetTrack(t.Context(), track.ID)
	if err != nil {
		t.Fatalf("GetTrack: %v", err)
	}
	if updated.PlayCount != 0 {
		t.Errorf("play_count = %d, want 0 (submission=false must not count as a play)", updated.PlayCount)
	}

	var count int
	if err := pool.QueryRow(t.Context(), "SELECT COUNT(*) FROM play_events").Scan(&count); err != nil {
		t.Fatalf("querying play_events: %v", err)
	}
	if count != 0 {
		t.Errorf("play_events count = %d, want 0", count)
	}
}

func TestScrobbleHandler_SubmissionFalseIgnoresLaterInvalidID(t *testing.T) {
	_, queries, h := testScrobbleEnv(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track One")

	url := "/rest/scrobble?u=alice&id=" + track.ID.String() + "&id=not-a-uuid&submission=false"
	req := handlerRequest(t, queries, http.MethodGet, url)
	rec := httptest.NewRecorder()
	h.ScrobbleHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	entries := getNowPlayingEntries(t, h, queries, "/rest/getNowPlaying?u=alice&f=json")
	if len(entries) != 1 || entries[0].ID != track.ID.String() {
		t.Errorf("nowPlaying = %+v, want track %s", entries, track.ID.String())
	}
}

func TestScrobbleHandler_MissingID(t *testing.T) {
	_, queries, h := testScrobbleEnv(t)
	seedUser(t, queries, "alice", "pw")

	req := handlerRequest(t, queries, http.MethodGet, "/rest/scrobble?u=alice")
	rec := httptest.NewRecorder()
	h.ScrobbleHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestScrobbleHandler_RepeatedIDWithoutTimeCountsAll(t *testing.T) {
	pool, queries, h := testScrobbleEnv(t)
	seedUser(t, queries, "alice", "pw")
	trackA := seedArtistAlbumTrack(t, queries, "Track A")
	trackB := seedArtistAlbumTrack(t, queries, "Track B")

	url := "/rest/scrobble?u=alice&id=" + trackA.ID.String() + "&id=" + trackB.ID.String() + "&id=" + trackA.ID.String()
	req := handlerRequest(t, queries, http.MethodGet, url)
	rec := httptest.NewRecorder()
	h.ScrobbleHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var eventCount int
	if err := pool.QueryRow(t.Context(), "SELECT COUNT(*) FROM play_events").Scan(&eventCount); err != nil {
		t.Fatalf("querying play_events: %v", err)
	}
	if eventCount != 3 {
		t.Fatalf("play_events count = %d, want 3", eventCount)
	}

	updatedA, err := queries.GetTrack(t.Context(), trackA.ID)
	if err != nil {
		t.Fatalf("GetTrack A: %v", err)
	}
	if updatedA.PlayCount != 2 {
		t.Errorf("trackA play_count = %d, want 2", updatedA.PlayCount)
	}
}

func TestScrobbleHandler_OutOfOrderKeepsLatestLastPlayedAt(t *testing.T) {
	_, queries, h := testScrobbleEnv(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track One")

	newer := time.Date(2026, time.September, 10, 12, 0, 0, 0, time.UTC)
	older := time.Date(2026, time.September, 1, 12, 0, 0, 0, time.UTC)

	for _, ts := range []time.Time{newer, older} {
		url := "/rest/scrobble?u=alice&id=" + track.ID.String() + "&time=" + strconv.FormatInt(ts.UnixMilli(), 10)
		req := handlerRequest(t, queries, http.MethodGet, url)
		rec := httptest.NewRecorder()
		h.ScrobbleHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
	}

	updated, err := queries.GetTrack(t.Context(), track.ID)
	if err != nil {
		t.Fatalf("GetTrack: %v", err)
	}
	if updated.PlayCount != 2 {
		t.Errorf("play_count = %d, want 2", updated.PlayCount)
	}
	if !updated.LastPlayedAt.Time.Equal(newer) {
		t.Errorf("last_played_at = %v, want %v", updated.LastPlayedAt.Time, newer)
	}
}

func TestScrobbleHandler_ImplausibleTimes(t *testing.T) {
	pool, queries, h := testScrobbleEnv(t)
	seedUser(t, queries, "alice", "pw")
	trackNeg := seedArtistAlbumTrack(t, queries, "Track Neg")
	trackFuture := seedArtistAlbumTrack(t, queries, "Track Future")
	trackSec := seedArtistAlbumTrack(t, queries, "Track Sec")

	futureMs := time.Now().UTC().Add(48 * time.Hour).UnixMilli()
	secTs := time.Date(2026, time.March, 15, 8, 30, 0, 0, time.UTC).Unix()

	before := time.Now().UTC().Add(-time.Second)
	for _, tc := range []struct {
		id  pgtype.UUID
		raw string
	}{
		{trackNeg.ID, "-1000"},
		{trackFuture.ID, strconv.FormatInt(futureMs, 10)},
		{trackSec.ID, strconv.FormatInt(secTs, 10)},
	} {
		url := "/rest/scrobble?u=alice&id=" + tc.id.String() + "&time=" + tc.raw
		req := handlerRequest(t, queries, http.MethodGet, url)
		rec := httptest.NewRecorder()
		h.ScrobbleHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("time=%s status = %d, body = %s", tc.raw, rec.Code, rec.Body.String())
		}
	}
	after := time.Now().UTC().Add(time.Second)

	for _, tc := range []struct {
		name string
		id   pgtype.UUID
	}{
		{"negative", trackNeg.ID},
		{"future", trackFuture.ID},
	} {
		var got time.Time
		if err := pool.QueryRow(t.Context(), "SELECT played_at FROM play_events WHERE track_id = $1", tc.id).Scan(&got); err != nil {
			t.Fatalf("querying %s: %v", tc.name, err)
		}
		if got.Before(before) || got.After(after) {
			t.Errorf("%s played_at = %v, want within [%v, %v]", tc.name, got, before, after)
		}
	}

	var gotSec time.Time
	if err := pool.QueryRow(t.Context(), "SELECT played_at FROM play_events WHERE track_id = $1", trackSec.ID).Scan(&gotSec); err != nil {
		t.Fatalf("querying seconds: %v", err)
	}
	wantSec := time.Unix(secTs, 0).UTC()
	if !gotSec.Equal(wantSec) {
		t.Errorf("seconds played_at = %v, want %v", gotSec, wantSec)
	}
}

func TestScrobbleHandler_InvalidTime(t *testing.T) {
	_, queries, h := testScrobbleEnv(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Track One")

	req := handlerRequest(t, queries, http.MethodGet, "/rest/scrobble?u=alice&id="+track.ID.String()+"&time=not-a-number")
	rec := httptest.NewRecorder()
	h.ScrobbleHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeGeneric)
}
