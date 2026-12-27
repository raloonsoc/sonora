package ingest

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func TestLoudnormAnalyze(t *testing.T) {
	result, err := loudnormAnalyze("testdata/test.flac")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.InputI == "" {
		t.Error("InputI is empty, want a parsed loudness value")
	}
}

func TestLoudnormAnalyze_SelectsFirstAudioStream(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "two_streams.mka")
	// Stream 0 is quiet stereo (-30 dB); stream 1 is loud 5.1 marked default so
	// ffmpeg without -map 0:a:0 would select stream 1 instead.
	if out, err := exec.Command(
		"ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=f=1000:d=2",
		"-f", "lavfi", "-i", "sine=f=1000:d=2",
		"-filter_complex", "[0]volume=-30dB,aformat=channel_layouts=stereo[a0];[1]aformat=channel_layouts=5.1[a1]",
		"-map", "[a0]", "-map", "[a1]",
		"-c:a", "flac",
		"-disposition:a:0", "0",
		"-disposition:a:1", "default",
		path,
	).CombinedOutput(); err != nil {
		t.Fatalf("generating two-stream mka: %v: %s", err, out)
	}

	result, err := loudnormAnalyze(path)
	if err != nil {
		t.Fatalf("loudnormAnalyze: %v", err)
	}
	lufs, err := strconv.ParseFloat(result.InputI, 64)
	if err != nil {
		t.Fatalf("parsing InputI %q: %v", result.InputI, err)
	}
	// Quiet stream is roughly -33 LUFS; loud 5.1 stream is above -10 LUFS.
	if lufs > -20 {
		t.Errorf("InputI = %.2f LUFS, want quiet first audio stream (<-20 LUFS)", lufs)
	}
}

func TestLoudnormAnalyze_MissingFile(t *testing.T) {
	_, err := loudnormAnalyze("testdata/does-not-exist.flac")
	if err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
}

func TestReplayGainFromLoudnorm(t *testing.T) {
	gain, err := replayGainFromLoudnorm(loudnormResult{InputI: "-21.75"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gain == nil {
		t.Fatal("gain is nil, want a value")
	}

	want := 3.75
	if *gain != want {
		t.Errorf("gain = %v, want %v", *gain, want)
	}
}

func TestReplayGainFromLoudnorm_InvalidInput(t *testing.T) {
	_, err := replayGainFromLoudnorm(loudnormResult{InputI: "not-a-number"})
	if err == nil {
		t.Fatal("expected error for invalid input_i, got nil")
	}
}

func TestReplayGainFromLoudnorm_NonFiniteInput(t *testing.T) {
	for _, value := range []string{"-inf", "+inf", "inf", "NaN"} {
		t.Run(value, func(t *testing.T) {
			gain, err := replayGainFromLoudnorm(loudnormResult{InputI: value})
			if err == nil {
				t.Fatalf("input_i=%q: got gain %v, want error", value, gain)
			}
		})
	}
}
