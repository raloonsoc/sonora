package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/raloonsoc/sonora/internal/lyrics"
	"github.com/raloonsoc/sonora/internal/rest"
)

// seedTrackWithLRC is like seedArtistAlbumTrack, but points the track at a
// real temp file with a sibling .lrc, so lyrics.Lookup can read a synced
// lyrics file without any network access. LyricsLRCLIBFallback stays false
// in every test in this file for the same reason: no test here should
// depend on reaching the real LRCLIB API.
func seedTrackWithLRC(t *testing.T, h *Handler, title, artistName, lrcContent string) (trackID string) {
	t.Helper()
	dir := t.TempDir()
	audioPath := dir + "/" + title + ".flac"
	if err := os.WriteFile(audioPath, []byte("not real audio, only the path matters here"), 0o644); err != nil {
		t.Fatalf("writing fake audio file: %v", err)
	}
	if lrcContent != "" {
		if err := os.WriteFile(dir+"/"+title+".lrc", []byte(lrcContent), 0o644); err != nil {
			t.Fatalf("writing .lrc file: %v", err)
		}
	}

	artist, err := h.Queries.CreateArtist(t.Context(), artistName)
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	album, err := h.Queries.CreateAlbum(t.Context(), createAlbumParams(artist.ID))
	if err != nil {
		t.Fatalf("creating album: %v", err)
	}
	track, err := h.Queries.CreateTrack(t.Context(), createTrackParams(title, album.ID, artist.ID, audioPath))
	if err != nil {
		t.Fatalf("creating track: %v", err)
	}
	return track.ID.String()
}

func TestLyricsHandler_ReturnsSyncedLinesFromLocalLRC(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries, LyricsLRCLIBFallback: false}

	lrc := "[00:01.00]First line\n[00:05.50]Second line\n"
	trackID := seedTrackWithLRC(t, h, "Synced Song", "Artist", lrc)

	req := httptest.NewRequest(http.MethodGet, "/rest/getLyricsBySongId?u=alice&id="+trackID+"&f=json", nil)
	rec := httptest.NewRecorder()
	h.LyricsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			LyricsList struct {
				StructuredLyrics []struct {
					Synced bool `json:"synced"`
					Line   []struct {
						Start int    `json:"start"`
						Value string `json:"value"`
					} `json:"line"`
				} `json:"structuredLyrics"`
			} `json:"lyricsList"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}

	lines := payload.SubsonicResponse.LyricsList.StructuredLyrics[0].Line
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2: %+v", len(lines), lines)
	}
	if lines[0].Value != "First line" || lines[0].Start != 1000 {
		t.Errorf("line[0] = %+v, want {Start:1000, Value:\"First line\"}", lines[0])
	}
	if lines[1].Start != 5500 {
		t.Errorf("line[1].Start = %d, want 5500", lines[1].Start)
	}
}

func TestLyricsHandler_NoLocalFileAndFallbackDisabled(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries, LyricsLRCLIBFallback: false}

	trackID := seedTrackWithLRC(t, h, "No Lyrics Song", "Artist", "")

	req := httptest.NewRequest(http.MethodGet, "/rest/getLyricsBySongId?u=alice&id="+trackID+"&f=json", nil)
	rec := httptest.NewRecorder()
	h.LyricsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			LyricsList struct {
				StructuredLyrics []struct {
					Line json.RawMessage `json:"line"`
				} `json:"structuredLyrics"`
			} `json:"lyricsList"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if got := string(payload.SubsonicResponse.LyricsList.StructuredLyrics[0].Line); got != "[]" {
		t.Errorf("line = %s, want an empty array for a track with no .lrc and no fallback", got)
	}
}

func TestLyricsHandler_TrackNotFound(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := httptest.NewRequest(http.MethodGet, "/rest/getLyricsBySongId?u=alice&id=00000000-0000-0000-0000-000000000000", nil)
	rec := httptest.NewRecorder()
	h.LyricsHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestLegacyLyricsHandler_MatchesByTitleAndArtist(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries, LyricsLRCLIBFallback: false}

	seedTrackWithLRC(t, h, "Shared Title", "Right Artist", "[00:00.00]Correct song\n")
	seedTrackWithLRC(t, h, "Shared Title", "Wrong Artist", "[00:00.00]Wrong song\n")

	req := httptest.NewRequest(http.MethodGet, "/rest/getLyrics?artist=Right+Artist&title=Shared+Title&f=json", nil)
	rec := httptest.NewRecorder()
	h.LegacyLyricsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Lyrics struct {
				Artist string `json:"artist"`
				Value  string `json:"value"`
			} `json:"lyrics"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if payload.SubsonicResponse.Lyrics.Artist != "Right Artist" {
		t.Errorf("artist = %q, want %q", payload.SubsonicResponse.Lyrics.Artist, "Right Artist")
	}
	if !strings.Contains(payload.SubsonicResponse.Lyrics.Value, "Correct song") {
		t.Errorf("value = %q, want it to contain %q", payload.SubsonicResponse.Lyrics.Value, "Correct song")
	}
}

func TestLegacyLyricsHandler_NoMatchReturnsEmptyLyrics(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := httptest.NewRequest(http.MethodGet, "/rest/getLyrics?artist=Nobody&title=Nonexistent+Song&f=json", nil)
	rec := httptest.NewRecorder()
	h.LegacyLyricsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Lyrics struct {
				Value string `json:"value"`
			} `json:"lyrics"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if payload.SubsonicResponse.Lyrics.Value != "" {
		t.Errorf("value = %q, want empty for no match", payload.SubsonicResponse.Lyrics.Value)
	}
}

func TestLegacyLyricsHandler_MissingTitle(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := httptest.NewRequest(http.MethodGet, "/rest/getLyrics?artist=Someone", nil)
	rec := httptest.NewRecorder()
	h.LegacyLyricsHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestLyricsHandler_WordTimesOnlyWhenEnhanced(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries, LyricsLRCLIBFallback: false}
	trackID := seedTrackWithLRC(t, h, "Word Song", "Artist",
		"[00:01.00]<00:01.00>Ñu <00:01.50>sides<00:02.25>\n[00:05.00]Plain line\n")

	const plain = `[{"lang":"und","synced":true,"line":[{"start":1000,"value":"Ñu sides"},{"start":5000,"value":"Plain line"}]}]`
	const enhanced = `[{"kind":"main","lang":"und","synced":true,"line":[{"start":1000,"value":"Ñu sides"},{"start":5000,"value":"Plain line"}],` +
		`"cueLine":[{"index":0,"start":1000,"end":2250,"value":"Ñu sides","cue":[` +
		`{"start":1000,"end":1500,"byteStart":0,"byteEnd":2,"value":"Ñu"},` +
		`{"start":1500,"end":2250,"byteStart":4,"byteEnd":8,"value":"sides"}]}]}]`

	for query, want := range map[string]string{"": plain, "&enhanced=false": plain, "&enhanced=true": enhanced} {
		req := httptest.NewRequest(http.MethodGet, "/rest/getLyricsBySongId?u=alice&id="+trackID+"&f=json"+query, nil)
		rec := httptest.NewRecorder()
		h.LyricsHandler(rec, req)

		var payload struct {
			SubsonicResponse struct {
				LyricsList struct {
					StructuredLyrics json.RawMessage `json:"structuredLyrics"`
				} `json:"lyricsList"`
			} `json:"subsonic-response"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
		}
		if got := string(payload.SubsonicResponse.LyricsList.StructuredLyrics); got != want {
			t.Errorf("query %q:\n got %s\nwant %s", query, got, want)
		}
	}
}

func TestNewStructuredLyricsOmitsPartialCueEnds(t *testing.T) {
	first, line := 1500, 3000
	got := newStructuredLyrics([]lyrics.Line{{
		TimestampMs: 1000,
		EndMs:       &line,
		Text:        "Both sides",
		Words: []lyrics.Word{
			{StartMs: 1000, EndMs: &first, Start: 0, End: 4},
			{StartMs: 1500, Start: 5, End: 10},
		},
	}}, true)

	cues := got.CueLine[0]
	if cues.End == nil || *cues.End != line {
		t.Errorf("cueLine end = %v, want %d", cues.End, line)
	}
	for _, cue := range cues.Cue {
		if cue.End != nil {
			t.Errorf("cue %q has end %d, want none", cue.Value, *cue.End)
		}
	}
}
