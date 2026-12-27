package subsonic

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/raloonsoc/sonora/internal/rest"
	"github.com/raloonsoc/sonora/internal/stats"
)

const (
	defaultWrappedCount = 10
	maxWrappedCount     = 100
	minWrappedYear      = 1970
)

type wrappedSubsonicResponse struct {
	baseResponse
	Wrapped wrappedEntry `json:"wrapped" xml:"wrapped"`
}

type wrappedEntry struct {
	Year              int             `json:"year" xml:"year,attr"`
	TimeZone          string          `json:"timeZone" xml:"timeZone,attr"`
	From              time.Time       `json:"from" xml:"from,attr"`
	To                time.Time       `json:"to" xml:"to,attr"`
	TotalPlays        int64           `json:"totalPlays" xml:"totalPlays,attr"`
	TotalSeconds      int64           `json:"totalSeconds" xml:"totalSeconds,attr"`
	DistinctTracks    int64           `json:"distinctTracks" xml:"distinctTracks,attr"`
	DistinctArtists   int64           `json:"distinctArtists" xml:"distinctArtists,attr"`
	LongestStreakDays int             `json:"longestStreakDays" xml:"longestStreakDays,attr"`
	MostActiveDay     *wrappedDay     `json:"mostActiveDay,omitempty" xml:"mostActiveDay,omitempty"`
	TopTracks         []wrappedTrack  `json:"topTracks" xml:"topTracks>track"`
	TopArtists        []wrappedArtist `json:"topArtists" xml:"topArtists>artist"`
	TopAlbums         []wrappedAlbum  `json:"topAlbums" xml:"topAlbums>album"`
	TopGenres         []wrappedGenre  `json:"topGenres" xml:"topGenres>genre"`
	PlaysByDay        []wrappedDay    `json:"playsByDay" xml:"playsByDay>day"`
}

type wrappedTrack struct {
	Title        string `json:"title" xml:"title,attr"`
	Artist       string `json:"artist" xml:"artist,attr"`
	Album        string `json:"album" xml:"album,attr"`
	Plays        int64  `json:"plays" xml:"plays,attr"`
	TotalSeconds int64  `json:"totalSeconds" xml:"totalSeconds,attr"`
}

type wrappedArtist struct {
	Name         string `json:"name" xml:"name,attr"`
	Plays        int64  `json:"plays" xml:"plays,attr"`
	TotalSeconds int64  `json:"totalSeconds" xml:"totalSeconds,attr"`
}

type wrappedAlbum struct {
	Name         string `json:"name" xml:"name,attr"`
	Artist       string `json:"artist" xml:"artist,attr"`
	Plays        int64  `json:"plays" xml:"plays,attr"`
	TotalSeconds int64  `json:"totalSeconds" xml:"totalSeconds,attr"`
}

type wrappedGenre struct {
	Name         string `json:"name" xml:"name,attr"`
	Plays        int64  `json:"plays" xml:"plays,attr"`
	TotalSeconds int64  `json:"totalSeconds" xml:"totalSeconds,attr"`
}

// wrappedDay carries a civil date rather than a timestamp: the day is already
// resolved in the requested time zone, and a "T00:00:00Z" suffix would make
// clients shift it again.
type wrappedDay struct {
	Date         string `json:"date" xml:"date,attr"`
	Plays        int64  `json:"plays" xml:"plays,attr"`
	TotalSeconds int64  `json:"totalSeconds" xml:"totalSeconds,attr"`
}

// GetWrappedHandler returns the authenticated user's listening summary for a
// calendar year. It is a Sonora addition, not part of the OpenSubsonic spec.
func (h *Handler) GetWrappedHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	loc, err := time.LoadLocation(param(r, "timeZone"))
	if err != nil || loc == time.Local {
		writeError(w, r, rest.CodeGeneric, "invalid timeZone: must be an IANA time zone name")
		return
	}

	currentYear := time.Now().In(loc).Year()
	year := currentYear
	// A bad year is rejected instead of defaulted: silently answering with
	// another year's numbers would look like valid data.
	if raw := param(r, "year"); raw != "" {
		year, err = strconv.Atoi(raw)
		if err != nil || year < minWrappedYear || year > currentYear {
			writeError(w, r, rest.CodeGeneric, "invalid year")
			return
		}
	}

	count := boundedSize(r, "count", defaultWrappedCount, maxWrappedCount)

	summary, err := stats.ForYear(r.Context(), h.Queries, user.ID, year, count, loc)
	if err != nil {
		slog.Error("subsonic: building wrapped failed", "error", err)
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, wrappedSubsonicResponse{
		baseResponse: newBaseResponse(),
		Wrapped:      newWrappedEntry(summary, year, loc),
	})
}

func newWrappedEntry(s stats.Summary, year int, loc *time.Location) wrappedEntry {
	entry := wrappedEntry{
		Year:              year,
		TimeZone:          loc.String(),
		From:              s.From,
		To:                s.To,
		TotalPlays:        s.TotalPlays,
		TotalSeconds:      s.TotalSeconds,
		DistinctTracks:    s.DistinctTracks,
		DistinctArtists:   s.DistinctArtists,
		LongestStreakDays: s.LongestStreakDays,
		TopTracks:         make([]wrappedTrack, len(s.TopTracks)),
		TopArtists:        make([]wrappedArtist, len(s.TopArtists)),
		TopAlbums:         make([]wrappedAlbum, len(s.TopAlbums)),
		TopGenres:         make([]wrappedGenre, len(s.TopGenres)),
		PlaysByDay:        make([]wrappedDay, len(s.PlaysByDay)),
	}
	if s.MostActiveDay != nil {
		day := newWrappedDay(*s.MostActiveDay)
		entry.MostActiveDay = &day
	}
	for i, t := range s.TopTracks {
		entry.TopTracks[i] = wrappedTrack{Title: t.Title, Artist: t.ArtistName, Album: t.AlbumName, Plays: t.Plays, TotalSeconds: t.TotalSeconds}
	}
	for i, a := range s.TopArtists {
		entry.TopArtists[i] = wrappedArtist{Name: a.ArtistName, Plays: a.Plays, TotalSeconds: a.TotalSeconds}
	}
	for i, a := range s.TopAlbums {
		entry.TopAlbums[i] = wrappedAlbum{Name: a.AlbumName, Artist: a.ArtistName, Plays: a.Plays, TotalSeconds: a.TotalSeconds}
	}
	for i, g := range s.TopGenres {
		entry.TopGenres[i] = wrappedGenre{Name: g.Genre, Plays: g.Plays, TotalSeconds: g.TotalSeconds}
	}
	for i, d := range s.PlaysByDay {
		entry.PlaysByDay[i] = newWrappedDay(d)
	}
	return entry
}

func newWrappedDay(d stats.DayStat) wrappedDay {
	return wrappedDay{Date: d.Date.Format(time.DateOnly), Plays: d.Plays, TotalSeconds: d.TotalSeconds}
}
