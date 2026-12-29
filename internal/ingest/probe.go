package ingest

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

type ffprobeFormat struct {
	Name     string            `json:"format_name"`
	Duration string            `json:"duration"`
	Size     string            `json:"size"`
	BitRate  string            `json:"bit_rate"`
	Tags     map[string]string `json:"tags"`
}

type ffprobeDisposition struct {
	AttachedPic int `json:"attached_pic"`
}

type ffprobeStream struct {
	CodecType        string             `json:"codec_type"`
	CodecName        string             `json:"codec_name"`
	SampleRate       string             `json:"sample_rate"`
	Channels         int                `json:"channels"`
	BitsPerRawSample string             `json:"bits_per_raw_sample"`
	Disposition      ffprobeDisposition `json:"disposition"`
	Tags             map[string]string  `json:"tags"`
}

type ffprobeOutput struct {
	Format  ffprobeFormat   `json:"format"`
	Streams []ffprobeStream `json:"streams"`
}

func normalizeTagKeys(tags map[string]string) map[string]string {
	normalized := make(map[string]string, len(tags))
	for k, v := range tags {
		normalized[strings.ToLower(k)] = v
	}
	return normalized
}

// mergeStreamTags fills tags the container lacks from the first audio stream.
// Ogg files (Vorbis, Opus) carry their comments there, so ffprobe reports no
// format-level tags for them at all.
func mergeStreamTags(output *ffprobeOutput) {
	for _, s := range output.Streams {
		if s.CodecType != "audio" {
			continue
		}
		for k, v := range normalizeTagKeys(s.Tags) {
			if output.Format.Tags[k] == "" {
				output.Format.Tags[k] = v
			}
		}
		return
	}
}

func probeFile(path string) (ffprobeOutput, error) {
	cmd := exec.Command("ffprobe", "-v", "quiet", "-protocol_whitelist", "file", "-print_format", "json", "-show_format", "-show_streams", path)
	output, err := cmd.Output()

	if err != nil {
		return ffprobeOutput{}, fmt.Errorf("ingest: running probe: %w", err)
	}

	var result ffprobeOutput
	if err := json.Unmarshal(output, &result); err != nil {
		return ffprobeOutput{}, fmt.Errorf("ingest: parsing ffprobe output: %w", err)
	}

	result.Format.Tags = normalizeTagKeys(result.Format.Tags)
	mergeStreamTags(&result)

	return result, nil
}
