package stats

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

// Summary aggregates a user's listening history over [From, To).
// Duration totals are approximate because Subsonic reports track duration
// rather than actual listened time.
type Summary struct {
	UserID            pgtype.UUID  `json:"userId"`
	From              time.Time    `json:"from"`
	To                time.Time    `json:"to"`
	TotalPlays        int64        `json:"totalPlays"`
	TotalSeconds      int64        `json:"totalSeconds"`
	DistinctTracks    int64        `json:"distinctTracks"`
	DistinctArtists   int64        `json:"distinctArtists"`
	TopTracks         []TrackStat  `json:"topTracks"`
	TopArtists        []ArtistStat `json:"topArtists"`
	TopAlbums         []AlbumStat  `json:"topAlbums"`
	TopGenres         []GenreStat  `json:"topGenres"`
	LongestStreakDays int          `json:"longestStreakDays"`
	MostActiveDay     *DayStat     `json:"mostActiveDay,omitempty"`
	PlaysByDay        []DayStat    `json:"playsByDay"`
}

type TrackStat struct {
	Title        string `json:"title"`
	ArtistName   string `json:"artistName"`
	AlbumName    string `json:"albumName"`
	Plays        int64  `json:"plays"`
	TotalSeconds int64  `json:"totalSeconds"`
}

type ArtistStat struct {
	ArtistName   string `json:"artistName"`
	Plays        int64  `json:"plays"`
	TotalSeconds int64  `json:"totalSeconds"`
}

type AlbumStat struct {
	AlbumName    string `json:"albumName"`
	ArtistName   string `json:"artistName"`
	Plays        int64  `json:"plays"`
	TotalSeconds int64  `json:"totalSeconds"`
}

type GenreStat struct {
	Genre        string `json:"genre"`
	Plays        int64  `json:"plays"`
	TotalSeconds int64  `json:"totalSeconds"`
}

type DayStat struct {
	Date         time.Time `json:"date"`
	Plays        int64     `json:"plays"`
	TotalSeconds int64     `json:"totalSeconds"`
}

func resolveLocation(loc *time.Location) (*time.Location, error) {
	if loc == nil {
		return time.UTC, nil
	}
	name := loc.String()
	if name == "Local" {
		return nil, fmt.Errorf("stats: invalid timezone %q: must be an IANA timezone name", name)
	}
	loaded, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("stats: invalid timezone %q: %w", name, err)
	}
	return loaded, nil
}

// ForYear returns the listening summary for the given calendar year in loc.
// loc must be an IANA timezone (nil defaults to UTC).
func ForYear(ctx context.Context, q sqlc.Querier, userID pgtype.UUID, year, topN int, loc *time.Location) (Summary, error) {
	loc, err := resolveLocation(loc)
	if err != nil {
		return Summary{}, err
	}
	from := time.Date(year, time.January, 1, 0, 0, 0, 0, loc)
	to := time.Date(year+1, time.January, 1, 0, 0, 0, 0, loc)
	return ForRange(ctx, q, userID, from, to, topN, loc)
}

// ForRange returns the listening summary for [from, to) using up to topN entries
// per leaderboard. Daily buckets are computed in loc, which must be an IANA
// timezone (nil defaults to UTC).
func ForRange(ctx context.Context, q sqlc.Querier, userID pgtype.UUID, from, to time.Time, topN int, loc *time.Location) (Summary, error) {
	loc, err := resolveLocation(loc)
	if err != nil {
		return Summary{}, err
	}
	if topN < 0 {
		topN = 0
	}

	fromTS := pgtype.Timestamptz{Time: from, Valid: true}
	toTS := pgtype.Timestamptz{Time: to, Valid: true}
	limit := int32(topN)

	totals, err := q.ListeningTotalsForUser(ctx, sqlc.ListeningTotalsForUserParams{
		UserID:   userID,
		FromTime: fromTS,
		ToTime:   toTS,
	})
	if err != nil {
		return Summary{}, err
	}

	topTrackRows, err := q.TopTracksForUser(ctx, sqlc.TopTracksForUserParams{
		UserID:   userID,
		FromTime: fromTS,
		ToTime:   toTS,
		RowLimit: limit,
	})
	if err != nil {
		return Summary{}, err
	}

	topArtistRows, err := q.TopArtistsForUser(ctx, sqlc.TopArtistsForUserParams{
		UserID:   userID,
		FromTime: fromTS,
		ToTime:   toTS,
		RowLimit: limit,
	})
	if err != nil {
		return Summary{}, err
	}

	topAlbumRows, err := q.TopAlbumsForUser(ctx, sqlc.TopAlbumsForUserParams{
		UserID:   userID,
		FromTime: fromTS,
		ToTime:   toTS,
		RowLimit: limit,
	})
	if err != nil {
		return Summary{}, err
	}

	topGenreRows, err := q.TopGenresForUser(ctx, sqlc.TopGenresForUserParams{
		UserID:   userID,
		FromTime: fromTS,
		ToTime:   toTS,
		RowLimit: limit,
	})
	if err != nil {
		return Summary{}, err
	}

	dayRows, err := q.PlaysByDayForUser(ctx, sqlc.PlaysByDayForUserParams{
		UserID:   userID,
		FromTime: fromTS,
		ToTime:   toTS,
		Tz:       loc.String(),
	})
	if err != nil {
		return Summary{}, err
	}

	topTracks := make([]TrackStat, len(topTrackRows))
	for i, row := range topTrackRows {
		topTracks[i] = TrackStat{
			Title:        row.Title,
			ArtistName:   row.ArtistName,
			AlbumName:    row.AlbumName,
			Plays:        row.PlayCount,
			TotalSeconds: row.TotalSeconds,
		}
	}

	topArtists := make([]ArtistStat, len(topArtistRows))
	for i, row := range topArtistRows {
		topArtists[i] = ArtistStat{
			ArtistName:   row.ArtistName,
			Plays:        row.PlayCount,
			TotalSeconds: row.TotalSeconds,
		}
	}

	topAlbums := make([]AlbumStat, len(topAlbumRows))
	for i, row := range topAlbumRows {
		topAlbums[i] = AlbumStat{
			AlbumName:    row.AlbumName,
			ArtistName:   row.AlbumArtistName,
			Plays:        row.PlayCount,
			TotalSeconds: row.TotalSeconds,
		}
	}

	topGenres := make([]GenreStat, len(topGenreRows))
	for i, row := range topGenreRows {
		topGenres[i] = GenreStat{
			Genre:        row.Genre,
			Plays:        row.PlayCount,
			TotalSeconds: row.TotalSeconds,
		}
	}

	playsByDay := make([]DayStat, len(dayRows))
	for i, row := range dayRows {
		t := row.Day.Time
		playsByDay[i] = DayStat{
			Date:         time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC),
			Plays:        row.PlayCount,
			TotalSeconds: row.TotalSeconds,
		}
	}

	return Summary{
		UserID:            userID,
		From:              from,
		To:                to,
		TotalPlays:        totals.PlayCount,
		TotalSeconds:      totals.TotalSeconds,
		DistinctTracks:    totals.DistinctTracks,
		DistinctArtists:   totals.DistinctArtists,
		TopTracks:         topTracks,
		TopArtists:        topArtists,
		TopAlbums:         topAlbums,
		TopGenres:         topGenres,
		LongestStreakDays: LongestStreak(playsByDay),
		MostActiveDay:     MostActiveDay(playsByDay),
		PlaysByDay:        playsByDay,
	}, nil
}

// LongestStreak returns the length in days of the longest consecutive run of
// civil calendar days with at least one play.
func LongestStreak(days []DayStat) int {
	dates := make([]time.Time, 0, len(days))
	for _, d := range days {
		if d.Plays <= 0 {
			continue
		}
		dates = append(dates, time.Date(d.Date.Year(), d.Date.Month(), d.Date.Day(), 0, 0, 0, 0, time.UTC))
	}
	if len(dates) == 0 {
		return 0
	}

	sort.Slice(dates, func(i, j int) bool {
		return dates[i].Before(dates[j])
	})

	longest := 1
	current := 1
	for i := 1; i < len(dates); i++ {
		if dates[i].Equal(dates[i-1]) {
			continue
		}
		if dates[i].Equal(dates[i-1].AddDate(0, 0, 1)) {
			current++
			if current > longest {
				longest = current
			}
		} else {
			current = 1
		}
	}
	return longest
}

// MostActiveDay returns the day with the most plays (breaking ties by total
// seconds, then earliest date), or nil if there are no plays.
func MostActiveDay(days []DayStat) *DayStat {
	var best *DayStat
	for i := range days {
		d := days[i]
		if d.Plays <= 0 {
			continue
		}
		if best == nil ||
			d.Plays > best.Plays ||
			(d.Plays == best.Plays && d.TotalSeconds > best.TotalSeconds) ||
			(d.Plays == best.Plays && d.TotalSeconds == best.TotalSeconds && d.Date.Before(best.Date)) {
			copied := d
			best = &copied
		}
	}
	return best
}
