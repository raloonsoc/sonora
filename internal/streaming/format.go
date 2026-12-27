package streaming

import "strings"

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
	case f == "aac", f == "alac", f == "m4a", f == "mp4":
		return "audio/mp4"
	case f == "ac3":
		return "audio/ac3"
	case f == "eac3", f == "ec3":
		return "audio/eac3"
	case f == "mka", f == "matroska":
		return "audio/x-matroska"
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
