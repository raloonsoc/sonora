package ingest

import (
	"math"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMeasureLoudness(t *testing.T) {
	if _, err := measureLoudness("testdata/test.flac", 44100); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMeasureLoudness_SelectsFirstAudioStream(t *testing.T) {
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

	lufs, err := measureLoudness(path, 44100)
	if err != nil {
		t.Fatalf("measureLoudness: %v", err)
	}
	// The quiet stream is about -51 LUFS and the loud 5.1 stream about -21.
	if lufs < -55 || lufs > -45 {
		t.Errorf("loudness = %.2f LUFS, want about -51 LUFS from the quiet first audio stream", lufs)
	}
}

func TestMeasureLoudness_MissingFile(t *testing.T) {
	_, err := measureLoudness("testdata/does-not-exist.flac", 44100)
	if err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
}

func TestMeasureLoudness_LowSampleRate(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found")
	}

	path := filepath.Join(t.TempDir(), "8khz.wav")
	if out, err := exec.Command(
		"ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=f=3000:d=4:r=8000",
		path,
	).CombinedOutput(); err != nil {
		t.Fatalf("generating 8 kHz wav: %v: %s", err, out)
	}

	lufs, err := measureLoudness(path, 8000)
	if err != nil {
		t.Fatalf("measureLoudness: %v", err)
	}
	// Measured at its native rate this tone reads -17.5 LUFS.
	if math.Abs(lufs-(-18)) > 0.2 {
		t.Errorf("loudness = %.2f LUFS, want about -18", lufs)
	}
}

// loudnorm ignored the last two channels of 7.1 and reported this file as silent.
func TestMeasureLoudness_CountsAll71Channels(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found")
	}

	path := filepath.Join(t.TempDir(), "side_only.flac")
	const tone = "0.1*sin(2*PI*1000*t)"
	if out, err := exec.Command(
		"ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "aevalsrc=0|0|0|0|0|0|"+tone+"|"+tone+":c=7.1:s=48000:d=2",
		path,
	).CombinedOutput(); err != nil {
		t.Fatalf("generating 7.1 flac: %v: %s", err, out)
	}

	lufs, err := measureLoudness(path, 48000)
	if err != nil {
		t.Fatalf("measureLoudness: %v", err)
	}
	if math.Abs(lufs-(-18.5)) > 0.5 {
		t.Errorf("loudness = %.2f LUFS, want about -18.5", lufs)
	}
}

func TestMeasureLoudness_SilenceHasNoGain(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found")
	}

	path := filepath.Join(t.TempDir(), "silence.flac")
	if out, err := exec.Command(
		"ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo", "-t", "2",
		path,
	).CombinedOutput(); err != nil {
		t.Fatalf("generating silent flac: %v: %s", err, out)
	}

	lufs, err := measureLoudness(path, 44100)
	if err != nil {
		t.Fatalf("measureLoudness: %v", err)
	}
	if gain, err := replayGainFromLoudness(lufs); err == nil {
		t.Errorf("silence (%v LUFS): got gain %v, want error", lufs, gain)
	}
}

func TestParseLoudness(t *testing.T) {
	const summary = `[Parsed_ebur128_0 @ 0x1] Summary:

  Integrated loudness:
    I:         -21.5 LUFS
    Threshold: -31.5 LUFS

  Loudness range:
    LRA:         0.1 LU
    Threshold: -41.5 LUFS
`
	tests := []struct {
		name    string
		output  string
		want    float64
		wantErr bool
	}{
		{name: "summary", output: summary, want: -21.5},
		{name: "tag that looks like the summary", output: "    I:         -3.0 LUFS\n" + summary, want: -21.5},
		{name: "no summary", output: "Stream mapping:\n", wantErr: true},
		{name: "invalid value", output: "    I:         loud LUFS\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseLoudness(tt.output)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("loudness = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestReplayGainFromLoudness(t *testing.T) {
	gain, err := replayGainFromLoudness(-21.75)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := 3.75; gain != want {
		t.Errorf("gain = %v, want %v", gain, want)
	}
}

func TestReplayGainFromLoudness_NotMeasurable(t *testing.T) {
	for _, lufs := range []float64{-70, -80, math.Inf(-1), math.Inf(1), math.NaN()} {
		if gain, err := replayGainFromLoudness(lufs); err == nil {
			t.Errorf("%v LUFS: got gain %v, want error", lufs, gain)
		}
	}
}
