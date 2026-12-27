package subsonic

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/lyrics"
	"github.com/raloonsoc/sonora/internal/rest"
)

type lyricsListSubsonicResponse struct {
	baseResponse
	LyricsList lyricsListElement `json:"lyricsList" xml:"lyricsList"`
}

type lyricsListElement struct {
	StructuredLyrics []structuredLyrics `json:"structuredLyrics,omitempty" xml:"structuredLyrics"`
}

type structuredLyrics struct {
	Kind    string      `json:"kind,omitempty" xml:"kind,attr,omitempty"`
	Lang    string      `json:"lang" xml:"lang,attr"`
	Synced  bool        `json:"synced" xml:"synced,attr"`
	Line    []lyricLine `json:"line" xml:"line"`
	CueLine []cueLine   `json:"cueLine,omitempty" xml:"cueLine,omitempty"`
}

// cueLine and cue are the word timing added by version 2 of the songLyrics
// extension: https://opensubsonic.netlify.app/docs/extensions/songlyrics/
type cueLine struct {
	Index int    `json:"index" xml:"index,attr"`
	Start int    `json:"start" xml:"start,attr"`
	End   *int   `json:"end,omitempty" xml:"end,attr,omitempty"`
	Value string `json:"value" xml:"value,attr"`
	Cue   []cue  `json:"cue" xml:"cue"`
}

// cue positions are inclusive byte offsets into the UTF-8 cueLine value.
type cue struct {
	Start     int    `json:"start" xml:"start,attr"`
	End       *int   `json:"end,omitempty" xml:"end,attr,omitempty"`
	ByteStart int    `json:"byteStart" xml:"byteStart,attr"`
	ByteEnd   int    `json:"byteEnd" xml:"byteEnd,attr"`
	Value     string `json:"value" xml:",chardata"`
}

type lyricLine struct {
	Start int    `json:"start" xml:"start,attr"`
	End   *int   `json:"end,omitempty" xml:"end,attr,omitempty"`
	Value string `json:"value" xml:",chardata"`
}

// Legacy (pre-OpenSubsonic) lyrics response: plain text only, no timestamps.
type legacyLyricsSubsonicResponse struct {
	baseResponse
	Lyrics legacyLyrics `json:"lyrics" xml:"lyrics"`
}

type legacyLyrics struct {
	Artist string `json:"artist,omitempty" xml:"artist,attr,omitempty"`
	Title  string `json:"title,omitempty" xml:"title,attr,omitempty"`
	Value  string `json:"value" xml:",chardata"`
}

func (h *Handler) LyricsHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}

	track, err := h.Queries.GetTrack(r.Context(), id)
	if err != nil {
		writeError(w, r, rest.CodeDataNotFound, "song not found")
		return
	}

	artist, err := h.Queries.GetArtist(r.Context(), track.ArtistID)
	if err != nil {
		writeError(w, r, rest.CodeDataNotFound, "artist not found")
		return
	}

	lines, err := lyrics.Lookup(r.Context(), track.Path, artist.Name, track.Title, "", int(track.DurationSeconds), h.LyricsLRCLIBFallback)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	enhanced, _ := strconv.ParseBool(param(r, "enhanced"))

	encodeResponse(w, r, lyricsListSubsonicResponse{
		baseResponse: newBaseResponse(),
		LyricsList: lyricsListElement{
			StructuredLyrics: []structuredLyrics{newStructuredLyrics(lines, enhanced)},
		},
	})
}

// newStructuredLyrics adds the version 2 fields only when enhanced is set:
// the extension requires the plain response to stay identical to version 1.
func newStructuredLyrics(lines []lyrics.Line, enhanced bool) structuredLyrics {
	result := structuredLyrics{
		Lang:   "und",
		Synced: true,
		Line:   make([]lyricLine, 0, len(lines)),
	}
	if enhanced {
		result.Kind = "main"
	}
	for index, line := range lines {
		element := lyricLine{Start: line.TimestampMs, Value: line.Text}
		if enhanced {
			element.End = line.EndMs
			if len(line.Words) > 0 {
				result.CueLine = append(result.CueLine, newCueLine(index, line))
			}
		}
		result.Line = append(result.Line, element)
	}
	return result
}

func newCueLine(index int, line lyrics.Line) cueLine {
	last := line.Words[len(line.Words)-1]
	result := cueLine{
		Index: index,
		Start: line.TimestampMs,
		End:   line.EndMs,
		Value: line.Text,
		Cue:   make([]cue, 0, len(line.Words)),
	}
	if result.End == nil {
		result.End = last.EndMs
	}
	// A cueLine must give an end for every cue or for none.
	allEnd := !slices.ContainsFunc(line.Words, func(word lyrics.Word) bool { return word.EndMs == nil })
	for _, word := range line.Words {
		element := cue{
			Start:     word.StartMs,
			ByteStart: word.Start,
			ByteEnd:   word.End - 1,
			Value:     line.Text[word.Start:word.End],
		}
		if allEnd {
			element.End = word.EndMs
		}
		result.Cue = append(result.Cue, element)
	}
	return result
}

// LegacyLyricsHandler implements the pre-OpenSubsonic getLyrics endpoint:
// lookup by free-text artist/title (no id) instead of a track id, and a
// flat plain-text response instead of structuredLyrics.
func (h *Handler) LegacyLyricsHandler(w http.ResponseWriter, r *http.Request) {
	artistParam := param(r, "artist")
	titleParam, ok := requiredParam(w, r, "title")
	if !ok {
		return
	}

	candidates, err := h.Queries.SearchTracksByTitle(r.Context(), sqlc.SearchTracksByTitleParams{
		Query:    titleParam,
		RowLimit: 50,
	})
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	var track *sqlc.Track
	var artist sqlc.Artist

	for _, candidate := range candidates {
		candidateArtist, err := h.Queries.GetArtist(r.Context(), candidate.ArtistID)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		if artistParam == "" || strings.EqualFold(candidateArtist.Name, artistParam) {
			c := candidate
			track = &c
			artist = candidateArtist
			break
		}
	}

	if track == nil {
		encodeResponse(w, r, legacyLyricsSubsonicResponse{
			baseResponse: newBaseResponse(),
			Lyrics:       legacyLyrics{},
		})
		return
	}

	lines, err := lyrics.Lookup(r.Context(), track.Path, artist.Name, track.Title, "", int(track.DurationSeconds), h.LyricsLRCLIBFallback)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	textLines := make([]string, 0, len(lines))
	for _, line := range lines {
		textLines = append(textLines, line.Text)
	}

	encodeResponse(w, r, legacyLyricsSubsonicResponse{
		baseResponse: newBaseResponse(),
		Lyrics: legacyLyrics{
			Artist: artist.Name,
			Title:  track.Title,
			Value:  strings.Join(textLines, "\n"),
		},
	})
}
