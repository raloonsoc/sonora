package lyrics

import (
	"cmp"
	"fmt"
	"slices"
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
		line = strings.TrimSuffix(line, "\r")
		var timestamps []int
		rest := line
		for strings.HasPrefix(rest, "[") {
			idx := strings.Index(rest, "]")
			if idx == -1 {
				break
			}
			timestampRaw := rest[1:idx]
			if len(timestampRaw) == 0 || timestampRaw[0] < '0' || timestampRaw[0] > '9' {
				break
			}
			timestamp, err := parseTimestamp(timestampRaw)
			if err != nil {
				// A bad first tag drops the line; after a good one it is text, e.g. "[2x]".
				break
			}
			timestamps = append(timestamps, timestamp)
			rest = rest[idx+1:]
		}
		if len(timestamps) == 0 {
			continue
		}

		text, words := parseWords(rest)
		for i, timestamp := range timestamps {
			entry := Line{
				TimestampMs: timestamp,
				Text:        text,
			}
			if i == 0 {
				entry.Words = words
			}
			result = append(result, entry)
		}
	}
	return finalizeLines(result), nil
}

// finalizeLines puts lines in play order before filling cue ends, since a
// last word's missing end comes from the chronologically next line.
func finalizeLines(lines []Line) []Line {
	slices.SortStableFunc(lines, func(a, b Line) int {
		return cmp.Compare(a.TimestampMs, b.TimestampMs)
	})
	fillCueEnds(lines)
	return lines
}

// fillCueEnds ensures each line's words either all have an EndMs or none do,
// matching the OpenSubsonic songLyrics v2 cue spec.
func fillCueEnds(lines []Line) {
	for i := range lines {
		words := lines[i].Words
		if len(words) == 0 || !slices.ContainsFunc(words, func(w Word) bool { return w.EndMs != nil }) {
			continue
		}
		filled := make([]Word, len(words))
		copy(filled, words)
		ok := true
		for j := range filled {
			if filled[j].EndMs != nil {
				continue
			}
			var end int
			switch {
			case j+1 < len(filled):
				end = filled[j+1].StartMs
			case lines[i].EndMs != nil:
				end = *lines[i].EndMs
			case i+1 < len(lines):
				end = lines[i+1].TimestampMs
			default:
				ok = false
			}
			if !ok || end < filled[j].StartMs {
				ok = false
				break
			}
			filled[j].EndMs = &end
		}
		if !ok {
			for j := range words {
				words[j].EndMs = nil
			}
			continue
		}
		lines[i].Words = filled
	}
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
