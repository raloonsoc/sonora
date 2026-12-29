package ingest

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// encodeAudio writes a one-second tone with no extension, as a download is.
func encodeAudio(t *testing.T, muxer string, args ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "download.part")
	full := append([]string{"-v", "error", "-y", "-f", "lavfi", "-i", "sine=d=1"}, args...)
	full = append(full, "-f", muxer, path)
	if output, err := exec.Command("ffmpeg", full...).CombinedOutput(); err != nil {
		t.Fatalf("encoding %s: %v\n%s", muxer, err, output)
	}
	return path
}

func TestPrepareImport_FillsMissingTags(t *testing.T) {
	want := ImportTags{Artist: "Some Artist", Title: "Some Title", Album: "Some Album"}
	tests := []struct {
		name, muxer, codec, extension string
	}{
		{"flac", "flac", "flac", ".flac"},
		{"mp3", "mp3", "libmp3lame", ".mp3"},
		{"m4a", "ipod", "aac", ".m4a"},
		{"raw aac", "adts", "aac", ".m4a"},
		{"opus", "opus", "libopus", ".opus"},
		{"ogg", "ogg", "flac", ".ogg"},
		{"wav", "wav", "pcm_s16le", ".wav"},
		{"matroska", "matroska", "libopus", ".mka"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := encodeAudio(t, tt.muxer, "-c:a", tt.codec)
			extension, tags, err := PrepareImport(t.Context(), path, want)
			if err != nil {
				t.Fatalf("PrepareImport: %v", err)
			}
			if extension != tt.extension || tags != want {
				t.Errorf("got %q %+v, want %q %+v", extension, tags, tt.extension, want)
			}
			output, err := probeFile(path)
			if err != nil {
				t.Fatalf("probing result: %v", err)
			}
			got := ImportTags{output.Format.Tags["artist"], output.Format.Tags["title"], output.Format.Tags["album"]}
			if got != want {
				t.Errorf("tags in file = %+v, want %+v", got, want)
			}
		})
	}
}

func TestPrepareImport_KeepsTagsInTheFile(t *testing.T) {
	path := encodeAudio(t, "opus", "-c:a", "libopus", "-metadata", "artist=Real", "-metadata", "title=Song", "-metadata", "album=LP")
	_, tags, err := PrepareImport(t.Context(), path, ImportTags{Artist: "x", Title: "x", Album: "x"})
	if err != nil {
		t.Fatalf("PrepareImport: %v", err)
	}
	if want := (ImportTags{"Real", "Song", "LP"}); tags != want {
		t.Errorf("tags = %+v, want %+v", tags, want)
	}
}

func TestPrepareImport_SingleIsNamedAfterItself(t *testing.T) {
	path := encodeAudio(t, "flac")
	_, tags, err := PrepareImport(t.Context(), path, ImportTags{Artist: "A", Title: "T"})
	if err != nil {
		t.Fatalf("PrepareImport: %v", err)
	}
	if tags.Album != "T" {
		t.Errorf("album = %q, want the title", tags.Album)
	}
}

func TestPrepareImport_RejectsWhatIsNotAudio(t *testing.T) {
	video := filepath.Join(t.TempDir(), "video.part")
	if output, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=d=1", "-f", "lavfi", "-i", "color=s=64x64:d=1",
		"-c:v", "mpeg4", "-c:a", "aac", "-f", "mp4", video).CombinedOutput(); err != nil {
		t.Fatalf("encoding video: %v\n%s", err, output)
	}
	if _, _, err := PrepareImport(t.Context(), video, ImportTags{Artist: "A", Title: "T"}); !errors.Is(err, ErrVideoFile) {
		t.Errorf("video error = %v, want ErrVideoFile", err)
	}

	page := filepath.Join(t.TempDir(), "page.part")
	if err := os.WriteFile(page, []byte("<html>not found</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PrepareImport(t.Context(), page, ImportTags{Artist: "A", Title: "T"}); err == nil {
		t.Error("an HTML page was accepted as audio")
	}
}

func TestPrepareImport_M4APlacesMoovBeforeMdat(t *testing.T) {
	path := encodeAudio(t, "ipod", "-c:a", "aac")
	if _, _, err := PrepareImport(t.Context(), path, ImportTags{Artist: "A", Title: "T", Album: "LP"}); err != nil {
		t.Fatalf("PrepareImport: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	moov := bytes.Index(data, []byte("moov"))
	mdat := bytes.Index(data, []byte("mdat"))
	if moov < 0 || mdat < 0 || moov >= mdat {
		t.Errorf("m4a atoms not faststart: moov=%d mdat=%d", moov, mdat)
	}
}
