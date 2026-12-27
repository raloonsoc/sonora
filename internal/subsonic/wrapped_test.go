package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
	"github.com/raloonsoc/sonora/internal/streaming"
)

func seedPlay(t *testing.T, queries *sqlc.Queries, user sqlc.User, title, artist string, playedAt time.Time) {
	t.Helper()
	if _, err := queries.InsertPlayEvent(t.Context(), sqlc.InsertPlayEventParams{
		UserID:          user.ID,
		Title:           title,
		ArtistName:      artist,
		AlbumName:       "Album",
		AlbumArtistName: artist,
		Genre:           pgtype.Text{String: "Rock", Valid: true},
		DurationSeconds: 100,
		PlayedAt:        pgtype.Timestamptz{Time: playedAt, Valid: true},
	}); err != nil {
		t.Fatalf("InsertPlayEvent: %v", err)
	}
}

func getWrapped(t *testing.T, queries *sqlc.Queries, query string) *httptest.ResponseRecorder {
	t.Helper()
	mux := NewRouter(&Handler{Queries: queries}, &streaming.Handler{Queries: queries})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, handlerRequest(t, queries, http.MethodGet, "/rest/getWrapped.view?"+query))
	return rec
}

func decodeWrapped(t *testing.T, rec *httptest.ResponseRecorder) wrappedEntry {
	t.Helper()
	var payload struct {
		Response struct {
			Status  string       `json:"status"`
			Wrapped wrappedEntry `json:"wrapped"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding response: %v\nbody: %s", err, rec.Body.String())
	}
	if payload.Response.Status != "ok" {
		t.Fatalf("status = %q, body = %s", payload.Response.Status, rec.Body.String())
	}
	return payload.Response.Wrapped
}

func TestGetWrappedHandler_SummarizesOnlyTheCallersYear(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	bob := seedUser(t, queries, "bob", "pw")

	seedPlay(t, queries, alice, "A", "One", time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC))
	seedPlay(t, queries, alice, "A", "One", time.Date(2025, 3, 2, 12, 0, 0, 0, time.UTC))
	seedPlay(t, queries, alice, "B", "Two", time.Date(2025, 3, 2, 13, 0, 0, 0, time.UTC))
	seedPlay(t, queries, alice, "Old", "One", time.Date(2024, 3, 2, 13, 0, 0, 0, time.UTC))
	seedPlay(t, queries, bob, "C", "Three", time.Date(2025, 3, 3, 12, 0, 0, 0, time.UTC))

	got := decodeWrapped(t, getWrapped(t, queries, "u=alice&f=json&year=2025&count=1"))

	if got.Year != 2025 || got.TimeZone != "UTC" {
		t.Errorf("year/timeZone = %d/%q, want 2025/UTC", got.Year, got.TimeZone)
	}
	if got.TotalPlays != 3 || got.TotalSeconds != 300 || got.DistinctTracks != 2 || got.DistinctArtists != 2 {
		t.Errorf("unexpected totals: %+v", got)
	}
	if got.LongestStreakDays != 2 {
		t.Errorf("longestStreakDays = %d, want 2", got.LongestStreakDays)
	}
	if got.MostActiveDay == nil || got.MostActiveDay.Date != "2025-03-02" {
		t.Errorf("mostActiveDay = %+v, want 2025-03-02", got.MostActiveDay)
	}
	if len(got.TopTracks) != 1 || got.TopTracks[0].Title != "A" || got.TopTracks[0].Plays != 2 {
		t.Errorf("topTracks = %+v, want only A with 2 plays", got.TopTracks)
	}
	if len(got.PlaysByDay) != 2 {
		t.Errorf("playsByDay = %+v, want 2 days", got.PlaysByDay)
	}
}

func TestGetWrappedHandler_TimeZoneMovesYearBoundary(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	// 00:30 on Jan 1st 2025 in Madrid.
	seedPlay(t, queries, alice, "A", "One", time.Date(2024, 12, 31, 23, 30, 0, 0, time.UTC))

	if got := decodeWrapped(t, getWrapped(t, queries, "u=alice&f=json&year=2025")); got.TotalPlays != 0 {
		t.Errorf("UTC totalPlays = %d, want 0", got.TotalPlays)
	}
	got := decodeWrapped(t, getWrapped(t, queries, "u=alice&f=json&year=2025&timeZone=Europe/Madrid"))
	if got.TotalPlays != 1 || len(got.PlaysByDay) != 1 || got.PlaysByDay[0].Date != "2025-01-01" {
		t.Errorf("Madrid wrapped = %+v, want one play on 2025-01-01", got)
	}
}

func TestGetWrappedHandler_EmptyDefaultsToCurrentYear(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	rec := getWrapped(t, queries, "u=alice&f=json")
	if got := decodeWrapped(t, rec); got.Year != time.Now().UTC().Year() || got.MostActiveDay != nil {
		t.Errorf("unexpected empty wrapped: %+v", got)
	}
	for _, field := range []string{"topTracks", "topArtists", "topAlbums", "topGenres", "playsByDay"} {
		if !strings.Contains(rec.Body.String(), `"`+field+`":[]`) {
			t.Errorf("%s should be an empty array, body: %s", field, rec.Body.String())
		}
	}
}

func TestGetWrappedHandler_XML(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	seedPlay(t, queries, alice, "A", "One", time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC))

	rec := getWrapped(t, queries, "u=alice&year=2025")
	var got struct {
		Wrapped wrappedEntry `xml:"wrapped"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding XML: %v\nbody: %s", err, rec.Body.String())
	}
	if got.Wrapped.TotalPlays != 1 || len(got.Wrapped.TopTracks) != 1 || got.Wrapped.TopTracks[0].Title != "A" {
		t.Errorf("unexpected XML wrapped: %s", rec.Body.String())
	}
}

func TestGetWrappedHandler_RejectsInvalidRequests(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	nextYear := strconv.Itoa(time.Now().Year() + 2)
	for _, query := range []string{"year=abc", "year=0", "year=" + nextYear, "timeZone=Not/AZone", "timeZone=Local"} {
		t.Run(query, func(t *testing.T) {
			assertErrorResponse(t, getWrapped(t, queries, "u=alice&f=json&"+query), rest.CodeGeneric)
		})
	}
	t.Run("unauthenticated", func(t *testing.T) {
		assertErrorResponse(t, getWrapped(t, queries, "f=json"), rest.CodeNotAuthorized)
	})
}
