package stats

import (
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

func date(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func TestLongestStreak(t *testing.T) {
	cases := []struct {
		name string
		days []DayStat
		want int
	}{
		{name: "empty", days: nil, want: 0},
		{name: "single day", days: []DayStat{{Date: date(2026, 1, 1), Plays: 1}}, want: 1},
		{name: "zero plays ignored", days: []DayStat{{Date: date(2026, 1, 1), Plays: 0}}, want: 0},
		{
			name: "consecutive with gap and unsorted",
			days: []DayStat{
				{Date: date(2026, 1, 5), Plays: 2},
				{Date: date(2026, 1, 1), Plays: 1},
				{Date: date(2026, 1, 6), Plays: 1},
				{Date: date(2026, 1, 2), Plays: 3},
				{Date: date(2026, 1, 7), Plays: 4},
			},
			want: 3,
		},
		{
			name: "duplicate date does not inflate streak",
			days: []DayStat{
				{Date: date(2026, 3, 1), Plays: 1},
				{Date: date(2026, 3, 1), Plays: 2},
				{Date: date(2026, 3, 2), Plays: 1},
			},
			want: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LongestStreak(tc.days); got != tc.want {
				t.Errorf("LongestStreak() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestMostActiveDay(t *testing.T) {
	if got := MostActiveDay(nil); got != nil {
		t.Fatalf("MostActiveDay(nil) = %+v, want nil", got)
	}

	days := []DayStat{
		{Date: date(2026, 2, 1), Plays: 5, TotalSeconds: 600},
		{Date: date(2026, 2, 2), Plays: 5, TotalSeconds: 900},
		{Date: date(2026, 2, 3), Plays: 3, TotalSeconds: 1200},
	}
	got := MostActiveDay(days)
	if got == nil {
		t.Fatal("MostActiveDay() = nil, want non-nil")
	}
	if !got.Date.Equal(date(2026, 2, 2)) {
		t.Errorf("MostActiveDay().Date = %v, want %v", got.Date, date(2026, 2, 2))
	}
}

func testQueries(t *testing.T) *sqlc.Queries {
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

	if _, err := pool.Exec(t.Context(), "TRUNCATE play_events, tracks, albums, artists, users CASCADE"); err != nil {
		t.Fatalf("truncating tables: %v", err)
	}
	return sqlc.New(pool)
}

func TestForYear_SummarizesSnapshotHistory(t *testing.T) {
	queries := testQueries(t)
	ctx := t.Context()

	user, err := queries.CreateUser(ctx, sqlc.CreateUserParams{
		Username:                  "alice",
		PasswordEncrypted:         []byte("hash"),
		PasswordSubsonicEncrypted: []byte("enc"),
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	insert := func(trackID pgtype.UUID, title, artist, album, genre string, secs int32, playedAt time.Time) {
		t.Helper()
		if err := queries.InsertPlayEvent(ctx, sqlc.InsertPlayEventParams{
			UserID:          user.ID,
			TrackID:         trackID,
			Title:           title,
			ArtistName:      artist,
			AlbumName:       album,
			Genre:           pgtype.Text{String: genre, Valid: genre != ""},
			DurationSeconds: secs,
			PlayedAt:        pgtype.Timestamptz{Time: playedAt, Valid: true},
		}); err != nil {
			t.Fatalf("InsertPlayEvent: %v", err)
		}
	}

	// Deleted track (NULL track_id) plays in 2026.
	insert(pgtype.UUID{}, "Song A", "Artist One", "Album One", "Rock", 180, time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC))
	insert(pgtype.UUID{}, "Song A", "Artist One", "Album One", "Rock", 180, time.Date(2026, 1, 11, 12, 0, 0, 0, time.UTC))
	insert(pgtype.UUID{}, "Song B", "Artist One", "Album One", "Rock", 200, time.Date(2026, 1, 12, 12, 0, 0, 0, time.UTC))
	insert(pgtype.UUID{}, "Song C", "Artist Two", "Album Two", "Jazz", 240, time.Date(2026, 1, 12, 15, 0, 0, 0, time.UTC))
	// Outside [2026, 2027) — must be excluded.
	insert(pgtype.UUID{}, "Old Song", "Artist Old", "Album Old", "Pop", 150, time.Date(2025, 12, 31, 23, 59, 59, 0, time.UTC))
	insert(pgtype.UUID{}, "Next Year", "Artist New", "Album New", "Pop", 150, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))

	summary, err := ForYear(ctx, queries, user.ID, 2026, 5)
	if err != nil {
		t.Fatalf("ForYear: %v", err)
	}

	if summary.TotalPlays != 4 {
		t.Errorf("TotalPlays = %d, want 4", summary.TotalPlays)
	}
	if summary.TotalSeconds != 800 {
		t.Errorf("TotalSeconds = %d, want 800", summary.TotalSeconds)
	}
	if summary.DistinctTracks != 3 {
		t.Errorf("DistinctTracks = %d, want 3", summary.DistinctTracks)
	}
	if summary.DistinctArtists != 2 {
		t.Errorf("DistinctArtists = %d, want 2", summary.DistinctArtists)
	}
	if summary.LongestStreakDays != 3 {
		t.Errorf("LongestStreakDays = %d, want 3", summary.LongestStreakDays)
	}
	if summary.MostActiveDay == nil || !summary.MostActiveDay.Date.Equal(date(2026, 1, 12)) || summary.MostActiveDay.Plays != 2 {
		t.Errorf("MostActiveDay = %+v, want 2026-01-12 with 2 plays", summary.MostActiveDay)
	}

	if len(summary.TopTracks) != 3 || summary.TopTracks[0].Title != "Song A" || summary.TopTracks[0].Plays != 2 {
		t.Errorf("TopTracks = %+v", summary.TopTracks)
	}
	if len(summary.TopArtists) != 2 || summary.TopArtists[0].ArtistName != "Artist One" || summary.TopArtists[0].Plays != 3 {
		t.Errorf("TopArtists = %+v", summary.TopArtists)
	}
	if len(summary.TopAlbums) != 2 || summary.TopAlbums[0].AlbumName != "Album One" || summary.TopAlbums[0].Plays != 3 {
		t.Errorf("TopAlbums = %+v", summary.TopAlbums)
	}
	if len(summary.TopGenres) != 2 || summary.TopGenres[0].Genre != "Rock" || summary.TopGenres[0].Plays != 3 {
		t.Errorf("TopGenres = %+v", summary.TopGenres)
	}
}
