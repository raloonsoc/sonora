package lyrics

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

const wordFile = `version: '1.0'
metadata:
  title: Song
  artist: Artist
lines:
- text: 막혀버린 talk
  start_ms: 3070
  end_ms: 5950
  words:
  - text: '막혀버린 '
    start_ms: 3070
  - text: talk
    start_ms: 3679
- text: No words
  start_ms: 6000
`

var wordLines = []Line{
	{
		TimestampMs: 3070,
		EndMs:       ms(5950),
		Text:        "막혀버린 talk",
		Words: []Word{
			{StartMs: 3070, Start: 0, End: 12},
			{StartMs: 3679, Start: 13, End: 17},
		},
	},
	{TimestampMs: 6000, Text: "No words"},
}

func serveLRCLIB(t *testing.T, exact *lrclibRecord, results []lrclibRecord) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body any = results
		if r.URL.Path == "/api/get" {
			if exact == nil {
				http.NotFound(w, r)
				return
			}
			body = exact
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	previous := lrclibURL
	lrclibURL = server.URL
	t.Cleanup(func() {
		lrclibURL = previous
		server.Close()
	})
}

func TestFetchFromLRCLIB(t *testing.T) {
	lrc := lrclibRecord{TrackName: "Song", ArtistName: "Artist", Duration: 196, SyncedLyrics: "[00:03.07]Exact"}
	other := lrclibRecord{TrackName: "Song", ArtistName: "Artist", Duration: 196, SyncedLyrics: "[00:03.07]Search"}
	word := lrclibRecord{TrackName: "Song", ArtistName: "Artist", Duration: 197, SyncedLyrics: "[00:03.07]Words", Lyricsfile: wordFile, HasWordSync: true}
	longer := word
	longer.Duration = 207
	differentTitle := word
	differentTitle.TrackName = "Song (Live)"
	differentArtist := word
	differentArtist.ArtistName = "Other Artist"
	fuzzyName := word
	fuzzyName.TrackName = "  song  "
	fuzzyName.ArtistName = " ARTIST "
	broken := word
	broken.Lyricsfile = "version: '9'"
	text := func(value string) []Line { return []Line{{TimestampMs: 3070, Text: value}} }

	tests := map[string]struct {
		exact   *lrclibRecord
		results []lrclibRecord
		want    []Line
	}{
		"exact match with words":                 {&word, nil, wordLines},
		"search has the words":                   {&lrc, []lrclibRecord{other, word}, wordLines},
		"search words match case and whitespace": {&lrc, []lrclibRecord{fuzzyName}, wordLines},
		"words of another version are not used":  {&lrc, []lrclibRecord{longer}, text("Exact")},
		"words of a different title not used":    {&lrc, []lrclibRecord{differentTitle}, text("Exact")},
		"words of a different artist not used":   {&lrc, []lrclibRecord{differentArtist}, text("Exact")},
		"no exact match and no words":            {nil, []lrclibRecord{{}, other}, text("Search")},
		"no exact match, another version's text": {nil, []lrclibRecord{longer}, text("Words")},
		"unreadable lyricsfile":                  {&broken, nil, text("Words")},
		"nothing":                                {nil, nil, nil},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			serveLRCLIB(t, test.exact, test.results)
			got, err := fetchFromLRCLIB(t.Context(), "Artist", "Song", "", 196)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("got %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestParseLyricsfileDropsWordsThatDoNotMatchTheLine(t *testing.T) {
	lines, err := parseLyricsfile("version: '1.0'\nlines:\n- text: Hello\n  start_ms: 1\n  words:\n  - text: Hel\n    start_ms: 1\n  - text: p\n    start_ms: 2\n")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []Line{{TimestampMs: 1, Text: "Hello"}}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got %+v, want %+v", lines, want)
	}
}

func TestParseLyricsfileRejectsAnOffset(t *testing.T) {
	if _, err := parseLyricsfile("version: '1.0'\nmetadata:\n  offset_ms: 100\n"); err == nil {
		t.Error("want an error for offset_ms")
	}
}
