package streaming

import "testing"

func TestContentTypeForFormat(t *testing.T) {
	for format, want := range map[string]string{
		"flac":      "audio/flac",
		"FLAC":      "audio/flac",
		" mp3 ":     "audio/mpeg",
		"aac":       "audio/mp4",
		"alac":      "audio/mp4",
		"m4a":       "audio/mp4",
		"opus":      "audio/opus",
		"vorbis":    "audio/ogg",
		"ogg":       "audio/ogg",
		"wav":       "audio/wav",
		"pcm_s16le": "audio/wav",
		"pcm_s24le": "audio/wav",
		"dsf":       "audio/dsf",
		"":          "",
	} {
		if got := ContentTypeForFormat(format); got != want {
			t.Errorf("ContentTypeForFormat(%q) = %q, want %q", format, got, want)
		}
	}
}
