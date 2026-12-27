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
