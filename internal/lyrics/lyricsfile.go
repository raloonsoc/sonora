package lyrics

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

const lyricsfileVersion = "1.0"

type lyricsfile struct {
	Version  string `yaml:"version"`
	Metadata struct {
		OffsetMs int `yaml:"offset_ms"`
	} `yaml:"metadata"`
	Lines []struct {
		Text    string `yaml:"text"`
		StartMs int    `yaml:"start_ms"`
		EndMs   *int   `yaml:"end_ms"`
		Words   []struct {
			Text    string `yaml:"text"`
			StartMs int    `yaml:"start_ms"`
			EndMs   *int   `yaml:"end_ms"`
		} `yaml:"words"`
	} `yaml:"lines"`
}

// parseLyricsfile reads LRCLIB's YAML format:
// https://github.com/tranxuanthang/lyricsfile/blob/main/SPECIFICATION.md
//
// The draft leaves the meaning of offset_ms open, so a file that uses it is
// rejected and the caller falls back to the LRC version of the same lyrics.
func parseLyricsfile(content string) ([]Line, error) {
	var file lyricsfile
	if err := yaml.Unmarshal([]byte(content), &file); err != nil {
		return nil, fmt.Errorf("lyrics: decoding lyricsfile: %w", err)
	}
	if file.Version != lyricsfileVersion {
		return nil, fmt.Errorf("lyrics: unsupported lyricsfile version %q", file.Version)
	}
	if file.Metadata.OffsetMs != 0 {
		return nil, fmt.Errorf("lyrics: unsupported lyricsfile offset")
	}

	lines := make([]Line, 0, len(file.Lines))
	for _, source := range file.Lines {
		line := Line{TimestampMs: source.StartMs, EndMs: source.EndMs, Text: source.Text}
		cursor := 0
		for _, word := range source.Words {
			text := strings.TrimSpace(word.Text)
			if text == "" {
				continue
			}
			at := strings.Index(line.Text[cursor:], text)
			if at == -1 {
				line.Words = nil
				break
			}
			start := cursor + at
			cursor = start + len(text)
			line.Words = append(line.Words, Word{
				StartMs: word.StartMs,
				EndMs:   word.EndMs,
				Start:   start,
				End:     cursor,
			})
		}
		line.Words = orderedWords(line.Words)
		lines = append(lines, line)
	}
	fillCueEnds(lines)
	return lines, nil
}
