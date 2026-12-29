package ingest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ErrUnsupportedFormat reports a file that is not one of the audio containers
// the library accepts.
var ErrUnsupportedFormat = errors.New("unsupported audio format")

// ImportTags are the tags a file needs before it can enter the library.
type ImportTags struct {
	Artist string
	Title  string
	Album  string
}

type container struct {
	extension string
	muxer     string
}

func containerFor(output ffprobeOutput) (container, bool) {
	codec := ""
	for _, s := range output.Streams {
		if s.CodecType == "audio" {
			codec = s.CodecName
			break
		}
	}
	// ffprobe names some demuxers with every alias they cover, such as
	// "mov,mp4,m4a,3gp,3g2,mj2".
	first, _, _ := strings.Cut(output.Format.Name, ",")
	switch first {
	case "flac":
		return container{".flac", "flac"}, true
	case "mp3":
		return container{".mp3", "mp3"}, true
	case "mov":
		return container{".m4a", "ipod"}, true
	case "aac":
		// Raw ADTS has nowhere to store tags.
		return container{".m4a", "ipod"}, true
	case "ogg":
		if codec == "opus" {
			return container{".opus", "opus"}, true
		}
		return container{".ogg", "ogg"}, true
	case "wav":
		return container{".wav", "wav"}, true
	case "matroska":
		return container{".mka", "matroska"}, true
	}
	return container{}, false
}

// PrepareImport checks that path is audio the library accepts and fills the
// tags it lacks from fallback; tags already in the file win. The type is read
// from the content, never from the name. It returns the extension the file
// should have and the resulting tags.
func PrepareImport(ctx context.Context, path string, fallback ImportTags) (string, ImportTags, error) {
	output, err := probeFile(path)
	if err != nil {
		return "", ImportTags{}, err
	}
	target, ok := containerFor(output)
	if !ok {
		return "", ImportTags{}, fmt.Errorf("ingest: %s is %q: %w", path, output.Format.Name, ErrUnsupportedFormat)
	}
	if _, err := trackFromProbe(path, output); err != nil {
		return "", ImportTags{}, err
	}

	tags := ImportTags{
		Artist: firstNonEmpty(output.Format.Tags["artist"], fallback.Artist),
		Title:  firstNonEmpty(output.Format.Tags["title"], fallback.Title),
	}
	// A track without an album is a single, named after itself.
	tags.Album = firstNonEmpty(output.Format.Tags["album"], fallback.Album, tags.Title)
	if tags.Artist == "" || tags.Title == "" {
		return "", ImportTags{}, fmt.Errorf("ingest: %s has no artist or title", path)
	}

	complete := output.Format.Tags["artist"] != "" && output.Format.Tags["title"] != "" && output.Format.Tags["album"] != ""
	if !complete || output.Format.Name == "aac" {
		if err := writeTags(ctx, path, target, tags); err != nil {
			return "", ImportTags{}, err
		}
	}
	return target.extension, tags, nil
}

// writeTags remuxes path in place, copying the audio untouched.
func writeTags(ctx context.Context, path string, target container, tags ImportTags) error {
	tmp := path + ".tagged.part"
	defer func() { _ = os.Remove(tmp) }()

	args := []string{"-v", "error", "-y", "-protocol_whitelist", "file", "-i", path, "-map", "0:a:0"}
	metadata := "-metadata"
	if target.muxer == "ogg" || target.muxer == "opus" {
		// Ogg keeps tags on the stream, and its muxers reject cover streams.
		metadata = "-metadata:s:a:0"
	} else if target.muxer != "wav" {
		args = append(args, "-map", "0:v?")
	}
	args = append(args, "-c", "copy",
		metadata, "artist="+tags.Artist,
		metadata, "title="+tags.Title,
		metadata, "album="+tags.Album)
	if target.muxer == "ipod" {
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, "-f", target.muxer, tmp)

	if output, err := exec.CommandContext(ctx, "ffmpeg", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("ingest: writing tags to %s: %w: %s", path, err, strings.TrimSpace(string(output)))
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("ingest: replacing %s: %w", path, err)
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
