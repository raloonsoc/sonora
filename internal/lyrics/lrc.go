package lyrics

import (
	"fmt"
	"strconv"
	"strings"
)

// Word is a timed slice of a line. Start and End are byte offsets into the
// line's Text, End excluded.
type Word struct {
	StartMs int
	EndMs   *int
	Start   int
	End     int
}

type Line struct {
	TimestampMs int
	EndMs       *int
	Text        string
	Words       []Word
}

func parseTimestamp(ts string) (int, error) {
	minutesRaw, rest, ok := strings.Cut(ts, ":")
	if !ok {
		return 0, fmt.Errorf("lyrics: malformed timestamp %q", ts)
	}
	secondsRaw, fractionRaw, _ := strings.Cut(rest, ".")

	minutes, err := strconv.ParseUint(minutesRaw, 10, 16)
	if err != nil {
		return 0, err
	}
	seconds, err := strconv.ParseUint(secondsRaw, 10, 16)
	if err != nil {
		return 0, err
	}

	millis := uint64(0)
	if fractionRaw != "" {
		if len(fractionRaw) > 3 {
			return 0, fmt.Errorf("lyrics: malformed timestamp %q", ts)
		}
		millis, err = strconv.ParseUint((fractionRaw + "00")[:3], 10, 16)
		if err != nil {
			return 0, err
		}
	}

	return int(minutes*60000 + seconds*1000 + millis), nil
}

func Parse(content string) ([]Line, error) {
	lines := strings.Split(content, "\n")
	var result []Line
	for _, line := range lines {
		if !strings.HasPrefix(line, "[") {
			continue
		}
		idx := strings.Index(line, "]")
		if idx == -1 {
			continue
		}
		timestampRaw := line[1:idx]
		if len(timestampRaw) == 0 || timestampRaw[0] < '0' || timestampRaw[0] > '9' {
			continue
		}
		timestamp, err := parseTimestamp(timestampRaw)
		if err != nil {
			return nil, err
		}

		text, words := parseWords(line[idx+1:])
		result = append(result, Line{
			TimestampMs: timestamp,
			Text:        text,
			Words:       words,
		})
	}
	return result, nil
}

// parseWords reads the inline <mm:ss.xx> tags of Enhanced LRC. Text without
// any of them is returned untouched.
func parseWords(raw string) (string, []Word) {
	before, startMs, rest, ok := cutWordTag(raw)
	if !ok {
		return raw, nil
	}

	var text strings.Builder
	text.WriteString(strings.TrimLeft(before, " \t"))
	var words []Word
	for ok {
		var segment string
		var nextMs int
		segment, nextMs, rest, ok = cutWordTag(rest)
		if text.Len() == 0 || strings.HasSuffix(text.String(), " ") {
			segment = strings.TrimLeft(segment, " \t")
		}
		offset := text.Len()
		text.WriteString(segment)
		if start, end, found := trimmedRange(segment); found {
			word := Word{StartMs: startMs, Start: offset + start, End: offset + end}
			if ok {
				word.EndMs = &nextMs
			}
			words = append(words, word)
		}
		startMs = nextMs
	}
	return strings.TrimRight(text.String(), " \t\r"), orderedWords(words)
}

// orderedWords returns nil when any word goes back in time or overlaps the
// next one. Clients cannot animate such a line, and its text is still good.
func orderedWords(words []Word) []Word {
	for i, word := range words {
		if word.EndMs != nil && *word.EndMs < word.StartMs {
			return nil
		}
		if i == 0 {
			continue
		}
		previous := words[i-1]
		if word.StartMs < previous.StartMs || (previous.EndMs != nil && word.StartMs < *previous.EndMs) {
			return nil
		}
	}
	return words
}

// cutWordTag splits raw around its first valid time tag. Without one, before
// is the whole text and ok is false.
func cutWordTag(raw string) (before string, ms int, after string, ok bool) {
	for from := 0; ; {
		open := strings.IndexByte(raw[from:], '<')
		if open == -1 {
			return raw, 0, "", false
		}
		open += from
		content, rest, closed := strings.Cut(raw[open+1:], ">")
		if !closed {
			return raw, 0, "", false
		}
		if ms, err := parseTimestamp(content); err == nil {
			return raw[:open], ms, rest, true
		}
		from = open + 1
	}
}

func trimmedRange(segment string) (start, end int, found bool) {
	trimmed := strings.TrimSpace(segment)
	if trimmed == "" {
		return 0, 0, false
	}
	start = strings.Index(segment, trimmed)
	return start, start + len(trimmed), true
}
