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

func TestTrackSuffixAndContentType(t *testing.T) {
	cases := []struct {
		format      string
		path        string
		wantSuffix  string
		wantContent string
	}{
		{"eac3", "/music/album/01.mp4", "mp4", "audio/mp4"},
		{"aac", "/music/album/01.MP4", "mp4", "audio/mp4"},
		{"flac", "/music/album/01.mka", "mka", "audio/x-matroska"},
		{"eac3", "/music/album/01.mka", "mka", "audio/x-matroska"},
		{"flac", "/music/album/01.flac", "flac", "audio/flac"},
		{"mp3", "/music/album/01.mp3", "mp3", "audio/mpeg"},
		{"aac", "/music/album/01.m4a", "aac", "audio/mp4"},
		{"alac", "/music/album/01.m4a", "alac", "audio/mp4"},
		{"opus", "/music/album/01.opus", "opus", "audio/opus"},
		{"vorbis", "/music/album/01.ogg", "vorbis", "audio/ogg"},
		{"pcm_s16le", "/music/album/01.wav", "pcm_s16le", "audio/wav"},
	}
	for _, tc := range cases {
		gotSuffix, gotContent := TrackSuffixAndContentType(tc.format, tc.path)
		if gotSuffix != tc.wantSuffix || gotContent != tc.wantContent {
			t.Errorf("TrackSuffixAndContentType(%q, %q) = (%q, %q), want (%q, %q)",
				tc.format, tc.path, gotSuffix, gotContent, tc.wantSuffix, tc.wantContent)
		}
	}
}
