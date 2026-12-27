package lyrics

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// durationToleranceSeconds matches the tolerance of LRCLIB's own /api/get.
const durationToleranceSeconds = 2

var lrclibURL = "https://lrclib.net"

type lrclibRecord struct {
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	Duration     float64 `json:"duration"`
	SyncedLyrics string  `json:"syncedLyrics"`
	Lyricsfile   string  `json:"lyricsfile"`
	HasWordSync  bool    `json:"hasWordSync"`
}

// lines prefers the word times of the lyricsfile. The LRC version is always
// good enough to show, so a lyricsfile that cannot be read is not an error.
func (r lrclibRecord) lines() ([]Line, error) {
	if r.HasWordSync {
		if lines, err := parseLyricsfile(r.Lyricsfile); err == nil && len(lines) > 0 {
			return lines, nil
		}
	}
	return Parse(r.SyncedLyrics)
}

func (r lrclibRecord) lasts(durationSeconds int) bool {
	return math.Abs(r.Duration-float64(durationSeconds)) <= durationToleranceSeconds
}

func normalizeName(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func (r lrclibRecord) matches(artist, track string) bool {
	return strings.EqualFold(normalizeName(r.ArtistName), normalizeName(artist)) &&
		strings.EqualFold(normalizeName(r.TrackName), normalizeName(track))
}

func getLRCLIB(ctx context.Context, path string, query url.Values, result any) (found bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, lrclibURL+path+"?"+query.Encode(), nil)
	if err != nil {
		return false, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("lyrics: lrclib returned status %d", resp.StatusCode)
	}
	return true, json.NewDecoder(resp.Body).Decode(result)
}

// fetchFromLRCLIB returns the best lyrics LRCLIB has. LRCLIB often keeps
// several records per song and only some carry word times, so an exact match
// without them is still compared against the search results.
func fetchFromLRCLIB(ctx context.Context, artist, track, album string, durationSeconds int) ([]Line, error) {
	var exact lrclibRecord
	_, err := getLRCLIB(ctx, "/api/get", url.Values{
		"artist_name": {artist},
		"track_name":  {track},
		"album_name":  {album},
		"duration":    {strconv.Itoa(durationSeconds)},
	}, &exact)
	if err != nil {
		return nil, err
	}
	if exact.HasWordSync {
		return exact.lines()
	}

	var results []lrclibRecord
	_, err = getLRCLIB(ctx, "/api/search", url.Values{"q": {artist + " " + track}}, &results)
	if err != nil {
		if exact.SyncedLyrics != "" {
			return exact.lines()
		}
		return nil, err
	}
	for _, record := range results {
		if record.HasWordSync && record.lasts(durationSeconds) && record.matches(artist, track) {
			return record.lines()
		}
	}
	if exact.SyncedLyrics != "" {
		return exact.lines()
	}
	for _, record := range results {
		if record.SyncedLyrics != "" {
			return Parse(record.SyncedLyrics)
		}
	}
	return nil, nil
}
