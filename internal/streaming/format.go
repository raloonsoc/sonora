package streaming

import (
	"path/filepath"
	"strings"
)

// TrackSuffixAndContentType returns the Subsonic suffix and MIME type for an
// original (non-transcoded) track file. For container formats that commonly
// wrap varied codecs (.mp4, .mka), the container extension determines both so
// e.g. E-AC-3 in MP4 is advertised as mp4 / audio/mp4 rather than audio/eac3.
// All previously supported extensions keep their codec-based mapping.
func TrackSuffixAndContentType(format, path string) (suffix, contentType string) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4":
		return "mp4", "audio/mp4"
	case ".mka":
		return "mka", "audio/x-matroska"
	default:
		return format, ContentTypeForFormat(format)
	}
}

// ContentTypeForFormat maps a track's ffprobe codec name (as stored in
// tracks.format) to the MIME type Sonora serves it with. Streams and Subsonic
// song metadata both use this so they always agree, and so the value never
// depends on the host's MIME database (macOS maps .flac to audio/x-flac,
// Debian to audio/flac). "audio/flac" is the IANA-registered type (RFC 9639).
func ContentTypeForFormat(format string) string {
	f := strings.ToLower(strings.TrimSpace(format))

	switch {
	case f == "":
		return ""
	case f == "flac":
		return "audio/flac"
	case f == "mp3":
		return "audio/mpeg"
	case f == "aac", f == "alac", f == "m4a":
		return "audio/mp4"
	case f == "opus":
		return "audio/opus"
	case f == "vorbis", f == "ogg":
		return "audio/ogg"
	case f == "wav", strings.HasPrefix(f, "pcm_"):
		return "audio/wav"
	default:
		return "audio/" + f
	}
}
