package ingest

import (
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"strconv"
)

const (
	referenceLUFS = -18.0
	// ebur128 reports its absolute gate, not -inf, when nothing is loud enough
	// to measure.
	silenceLUFS = -70.0
	// ebur128's K-weighting drifts by up to 0.5 dB at low sample rates, so
	// slower sources are resampled to this rate first.
	minLoudnessSampleRate = 48000
)

var integratedLoudness = regexp.MustCompile(`(?m)^\s*I:\s+(\S+) LUFS\s*$`)

func measureLoudness(path string, sampleRate int) (float64, error) {
	// framelog=quiet would be the obvious choice but needs ffmpeg 6.0; verbose
	// keeps per-frame lines out of the default log level on older versions too.
	filter := "ebur128=framelog=verbose"
	if sampleRate > 0 && sampleRate < minLoudnessSampleRate {
		filter = fmt.Sprintf("aresample=%d,%s", minLoudnessSampleRate, filter)
	}
	// -map 0:a:0 keeps ReplayGain analysis on the same first audio stream as
	// ingest and transcoding in multi-track containers.
	cmd := exec.Command("ffmpeg", "-hide_banner", "-nostats", "-i", path, "-map", "0:a:0", "-vn", "-af", filter, "-f", "null", "-")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("ingest: running ffmpeg ebur128: %w", err)
	}
	return parseLoudness(string(output))
}

func parseLoudness(output string) (float64, error) {
	// File tags are printed before the summary and could look like it, so only
	// the last match is trusted.
	matches := integratedLoudness.FindAllStringSubmatch(output, -1)
	if len(matches) == 0 {
		return 0, fmt.Errorf("ingest: integrated loudness not found in ebur128 output")
	}
	value := matches[len(matches)-1][1]
	lufs, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, fmt.Errorf("ingest: parsing integrated loudness: %w", err)
	}
	return lufs, nil
}

func replayGainFromLoudness(lufs float64) (float64, error) {
	if math.IsNaN(lufs) || math.IsInf(lufs, 0) || lufs <= silenceLUFS {
		return 0, fmt.Errorf("ingest: no measurable loudness: %v LUFS", lufs)
	}
	return referenceLUFS - lufs, nil
}
