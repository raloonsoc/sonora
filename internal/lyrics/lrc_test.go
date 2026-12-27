package lyrics

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	content := "[ar:Some Artist]\n" +
		"[00:12.34]First line\n" +
		"[00:15.80]Second line\n" +
		"\n" +
		"[01:05.00]Third line"

	lines, err := Parse(content)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []Line{
		{TimestampMs: 12340, Text: "First line"},
		{TimestampMs: 15800, Text: "Second line"},
		{TimestampMs: 65000, Text: "Third line"},
	}

	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d: %+v", len(lines), len(want), lines)
	}
	for i, l := range lines {
		if !reflect.DeepEqual(l, want[i]) {
			t.Errorf("line %d: got %+v, want %+v", i, l, want[i])
		}
	}
}

func TestParseMalformedLine(t *testing.T) {
	content := "[00:12.34]Good line\n" +
		"[no closing bracket\n" +
		"[00:20.00]Another good line"

	lines, err := Parse(content)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2: %+v", len(lines), lines)
	}
}

func TestParseEmptyContent(t *testing.T) {
	lines, err := Parse("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 0 {
		t.Fatalf("got %d lines, want 0", len(lines))
	}
}

func ms(value int) *int { return &value }

func TestParseReadsEnhancedLRCWords(t *testing.T) {
	want := []Line{{
		TimestampMs: 1000,
		Text:        "Ñu sides",
		Words: []Word{
			{StartMs: 1000, EndMs: ms(1500), Start: 0, End: 3},
			{StartMs: 1500, EndMs: ms(2250), Start: 4, End: 9},
		},
	}}

	for _, content := range []string{
		"[00:01.00]<00:01.00>Ñu <00:01.50>sides<00:02.25>",
		"[00:01.000] <00:01.000> Ñu <00:01.500> sides <00:02.250>\r",
	} {
		lines, err := Parse(content)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(lines, want) {
			t.Errorf("Parse(%q) = %+v, want %+v", content, lines, want)
		}
	}
}

func TestParseKeepsAngleBracketsThatAreNotTimes(t *testing.T) {
	lines, err := Parse("[00:01.00]I <3 you <a:b>")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []Line{{TimestampMs: 1000, Text: "I <3 you <a:b>"}}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got %+v, want %+v", lines, want)
	}
}

func TestParseTimestampRejectsMalformedInput(t *testing.T) {
	for _, raw := range []string{"12", "aa:01.00", "00:-1.00", "00:01.0000", ""} {
		if got, err := parseTimestamp(raw); err == nil {
			t.Errorf("parseTimestamp(%q) = %d, want an error", raw, got)
		}
	}
}

func TestParseDropsWordsThatGoBackInTime(t *testing.T) {
	lines, err := Parse("[00:01.00]<00:02.00>Both <00:01.00>sides")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []Line{{TimestampMs: 1000, Text: "Both sides"}}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got %+v, want %+v", lines, want)
	}
}

func TestParseSkipsMalformedTimestamps(t *testing.T) {
	content := "[00:01.00]First\n" +
		"[00:02.0000]Too many fraction digits\n" +
		"[1:02:03.00]Hours\n" +
		"[00:03.00][00:04.0000]Mixed bad timestamp\n" +
		"[00:05.00]Last"

	lines, err := Parse(content)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []Line{
		{TimestampMs: 1000, Text: "First"},
		{TimestampMs: 3000, Text: "[00:04.0000]Mixed bad timestamp"},
		{TimestampMs: 5000, Text: "Last"},
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got %+v, want %+v", lines, want)
	}
}

func TestParseMultipleTimestampsAndSort(t *testing.T) {
	content := "[00:12.00][00:45.00]<00:12.00>chorus <00:12.50>line<00:13.00>\n" +
		"[00:20.00]middle"

	lines, err := Parse(content)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []Line{
		{
			TimestampMs: 12000,
			Text:        "chorus line",
			Words: []Word{
				{StartMs: 12000, EndMs: ms(12500), Start: 0, End: 6},
				{StartMs: 12500, EndMs: ms(13000), Start: 7, End: 11},
			},
		},
		{TimestampMs: 20000, Text: "middle"},
		{TimestampMs: 45000, Text: "chorus line"},
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got %+v, want %+v", lines, want)
	}
}

func TestParseStripsCRLFOnPlainLines(t *testing.T) {
	lines, err := Parse("[00:01.00]First line\r\n[00:02.00]Second line\r")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []Line{
		{TimestampMs: 1000, Text: "First line"},
		{TimestampMs: 2000, Text: "Second line"},
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got %+v, want %+v", lines, want)
	}
}

func TestParseFillsPartialCueEnds(t *testing.T) {
	t.Run("uses next line timestamp", func(t *testing.T) {
		lines, err := Parse("[00:12.00]<00:12.00>Hola <00:12.50>mundo\n[00:15.00]Next")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []Line{
			{
				TimestampMs: 12000,
				Text:        "Hola mundo",
				Words: []Word{
					{StartMs: 12000, EndMs: ms(12500), Start: 0, End: 4},
					{StartMs: 12500, EndMs: ms(15000), Start: 5, End: 10},
				},
			},
			{TimestampMs: 15000, Text: "Next"},
		}
		if !reflect.DeepEqual(lines, want) {
			t.Errorf("got %+v, want %+v", lines, want)
		}
	})

	t.Run("last line without end drops all cue ends", func(t *testing.T) {
		lines, err := Parse("[00:12.00]<00:12.00>Hola <00:12.50>mundo")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []Line{{
			TimestampMs: 12000,
			Text:        "Hola mundo",
			Words: []Word{
				{StartMs: 12000, Start: 0, End: 4},
				{StartMs: 12500, Start: 5, End: 10},
			},
		}}
		if !reflect.DeepEqual(lines, want) {
			t.Errorf("got %+v, want %+v", lines, want)
		}
	})

	t.Run("next line before last word drops all cue ends", func(t *testing.T) {
		lines, err := Parse("[00:12.00]<00:12.00>Hola <00:16.00>mundo\n[00:15.00]Next")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []Line{
			{
				TimestampMs: 12000,
				Text:        "Hola mundo",
				Words: []Word{
					{StartMs: 12000, Start: 0, End: 4},
					{StartMs: 16000, Start: 5, End: 10},
				},
			},
			{TimestampMs: 15000, Text: "Next"},
		}
		if !reflect.DeepEqual(lines, want) {
			t.Errorf("got %+v, want %+v", lines, want)
		}
	})
}

func TestFillCueEndsLyricsfile(t *testing.T) {
	raw := "version: '1.0'\nlines:\n" +
		"- text: Hello world\n" +
		"  start_ms: 1000\n" +
		"  end_ms: 3000\n" +
		"  words:\n" +
		"  - text: Hello\n" +
		"    start_ms: 1000\n" +
		"  - text: world\n" +
		"    start_ms: 1800\n" +
		"    end_ms: 2500\n" +
		"- text: Second line\n" +
		"  start_ms: 4000\n" +
		"  words:\n" +
		"  - text: Second\n" +
		"    start_ms: 4000\n" +
		"    end_ms: 4500\n" +
		"  - text: line\n" +
		"    start_ms: 4600\n" +
		"- text: Third line\n" +
		"  start_ms: 6000\n"

	lines, err := parseLyricsfile(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []Line{
		{
			TimestampMs: 1000,
			EndMs:       ms(3000),
			Text:        "Hello world",
			Words: []Word{
				{StartMs: 1000, EndMs: ms(1800), Start: 0, End: 5},
				{StartMs: 1800, EndMs: ms(2500), Start: 6, End: 11},
			},
		},
		{
			TimestampMs: 4000,
			Text:        "Second line",
			Words: []Word{
				{StartMs: 4000, EndMs: ms(4500), Start: 0, End: 6},
				{StartMs: 4600, EndMs: ms(6000), Start: 7, End: 11},
			},
		},
		{
			TimestampMs: 6000,
			Text:        "Third line",
		},
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got %+v, want %+v", lines, want)
	}
}

func TestParseKeepsBracketedTextAfterTimestamp(t *testing.T) {
	lines, err := Parse("[00:12.00][2x]Chorus")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []Line{{TimestampMs: 12000, Text: "[2x]Chorus"}}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got %+v, want %+v", lines, want)
	}
}

func TestLyricsfileFillsEndsInPlayOrder(t *testing.T) {
	raw := "version: '1.0'\nlines:\n" +
		"- text: Hello world\n" +
		"  start_ms: 1000\n" +
		"  words:\n" +
		"  - text: Hello\n" +
		"    start_ms: 1000\n" +
		"    end_ms: 1500\n" +
		"  - text: world\n" +
		"    start_ms: 1600\n" +
		"- text: Last\n" +
		"  start_ms: 6000\n" +
		"- text: Middle\n" +
		"  start_ms: 3000\n"

	lines, err := parseLyricsfile(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := []string{lines[0].Text, lines[1].Text, lines[2].Text}; !reflect.DeepEqual(got, []string{"Hello world", "Middle", "Last"}) {
		t.Fatalf("lines not in play order: %v", got)
	}
	if end := lines[0].Words[1].EndMs; end == nil || *end != 3000 {
		t.Errorf("last word end = %v, want 3000", end)
	}
}
