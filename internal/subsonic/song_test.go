package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"math"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

func TestNewSongEntryJSONShape(t *testing.T) {
	starred := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	track := sqlc.Track{
		ID:              mustTestUUID(t, "11111111-1111-1111-1111-111111111111"),
		Title:           "Song",
		AlbumID:         mustTestUUID(t, "22222222-2222-2222-2222-222222222222"),
		ArtistID:        mustTestUUID(t, "33333333-3333-3333-3333-333333333333"),
		Genre:           "Rock",
		TrackNumber:     3,
		DiscNumber:      1,
		DurationSeconds: 123,
		Path:            "/music/song.flac",
		Format:          "flac",
		BitDepth:        24,
		SampleRate:      44100,
		Channels:        2,
		BitRate:         320000,
		SizeBytes:       12345,
	}
	album := sqlc.Album{
		ID:          track.AlbumID,
		Title:       "Album",
		ArtistID:    track.ArtistID,
		ReleaseYear: pgtype.Int4{Int32: 2020, Valid: true},
	}
	artist := sqlc.Artist{ID: track.ArtistID, Name: "Artist"}
	artists := []artistID3Ref{{ID: artist.ID.String(), Name: artist.Name}}

	entry := newSongEntry(track, album, artist, artists, "Display", entryAnnotations{Starred: &starred})
	fields := marshalJSONFields(t, entry)

	assertJSONFields(t, fields, []string{
		"id", "parent", "title", "isDir", "isVideo", "type", "albumId", "album",
		"artistId", "artist", "coverArt", "duration", "bitRate", "bitDepth",
		"samplingRate", "channelCount", "track", "year", "genre", "size",
		"discNumber", "suffix", "contentType", "path", "artists",
		"displayArtist", "starred",
	})
	if got := fields["id"]; got != track.ID.String() {
		t.Errorf("id = %v, want %q", got, track.ID.String())
	}
	if got := fields["albumId"]; got != album.ID.String() {
		t.Errorf("albumId = %v, want %q", got, album.ID.String())
	}
	if got := fields["album"]; got != album.Title {
		t.Errorf("album = %v, want %q", got, album.Title)
	}
	if got := fields["artist"]; got != artist.Name {
		t.Errorf("artist = %v, want %q", got, artist.Name)
	}
	if got := fields["coverArt"]; got != album.ID.String() {
		t.Errorf("coverArt = %v, want %q", got, album.ID.String())
	}
	if got := fields["contentType"]; got != "audio/flac" {
		t.Errorf("contentType = %v, want audio/flac", got)
	}
	if got := fields["year"]; got != float64(2020) {
		t.Errorf("year = %v, want 2020", got)
	}
	if got := fields["bitRate"]; got != float64(320) {
		t.Errorf("bitRate = %v, want 320", got)
	}

	unstarred := marshalJSONFields(t, newSongEntry(track, album, artist, artists, "Display", entryAnnotations{}))
	assertJSONFields(t, unstarred, []string{
		"id", "parent", "title", "isDir", "isVideo", "type", "albumId", "album",
		"artistId", "artist", "coverArt", "duration", "bitRate", "bitDepth",
		"samplingRate", "channelCount", "track", "year", "genre", "size",
		"discNumber", "suffix", "contentType", "path", "artists", "displayArtist",
	})

	withoutContext := marshalJSONFields(t, newSongEntry(track, sqlc.Album{}, sqlc.Artist{}, nil, "", entryAnnotations{}))
	if withoutContext["album"] != "" || withoutContext["artist"] != "" {
		t.Errorf("track without album/artist context should not invent metadata: %+v", withoutContext)
	}
	if _, present := withoutContext["coverArt"]; present {
		t.Errorf("coverArt should be omitted when absent, got %v", withoutContext["coverArt"])
	}
}

func TestNewSongEntryXMLShape(t *testing.T) {
	starred := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	track := sqlc.Track{ID: mustTestUUID(t, "11111111-1111-1111-1111-111111111111"), Title: "Song", Format: "flac"}
	entry := newSongEntry(track, sqlc.Album{}, sqlc.Artist{}, nil, "", entryAnnotations{Starred: &starred})

	type xmlSong struct {
		XMLName xml.Name   `xml:"song"`
		Attrs   []xml.Attr `xml:",any,attr"`
	}
	wrapped := struct {
		XMLName xml.Name `xml:"song"`
		songEntry
	}{songEntry: entry}
	data, err := xml.Marshal(wrapped)
	if err != nil {
		t.Fatalf("marshaling XML: %v", err)
	}
	var decoded xmlSong
	if err := xml.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshaling XML: %v", err)
	}
	assertXMLAttrs(t, decoded.Attrs, []string{
		"id", "title", "isDir", "isVideo", "type", "album",
		"artist", "duration", "bitRate", "bitDepth",
		"samplingRate", "channelCount", "year", "genre", "size",
		"suffix", "contentType", "path", "displayArtist", "starred",
	})

	unstarred := struct {
		XMLName xml.Name `xml:"song"`
		songEntry
	}{songEntry: newSongEntry(track, sqlc.Album{}, sqlc.Artist{}, nil, "", entryAnnotations{})}
	data, err = xml.Marshal(unstarred)
	if err != nil {
		t.Fatalf("marshaling XML: %v", err)
	}
	decoded.Attrs = nil
	if err := xml.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshaling XML: %v", err)
	}
	assertXMLAttrs(t, decoded.Attrs, []string{
		"id", "title", "isDir", "isVideo", "type", "album",
		"artist", "duration", "bitRate", "bitDepth",
		"samplingRate", "channelCount", "year", "genre", "size",
		"suffix", "contentType", "path", "displayArtist",
	})
}

func TestNewSongEntryTrackAndDiscOmitZero(t *testing.T) {
	track := sqlc.Track{
		ID:          mustTestUUID(t, "11111111-1111-1111-1111-111111111111"),
		Title:       "Song",
		Format:      "flac",
		TrackNumber: 0,
		DiscNumber:  0,
	}
	fields := marshalJSONFields(t, newSongEntry(track, sqlc.Album{}, sqlc.Artist{}, nil, "", entryAnnotations{}))
	if _, ok := fields["track"]; ok {
		t.Errorf("JSON track should be omitted when 0, got %v", fields["track"])
	}
	if _, ok := fields["discNumber"]; ok {
		t.Errorf("JSON discNumber should be omitted when 0, got %v", fields["discNumber"])
	}

	track.TrackNumber = 4
	track.DiscNumber = 2
	entry := newSongEntry(track, sqlc.Album{}, sqlc.Artist{}, nil, "", entryAnnotations{})
	fields = marshalJSONFields(t, entry)
	if got := fields["track"]; got != float64(4) {
		t.Errorf("JSON track = %v, want 4", got)
	}
	if got := fields["discNumber"]; got != float64(2) {
		t.Errorf("JSON discNumber = %v, want 2", got)
	}

	wrapped := struct {
		XMLName xml.Name `xml:"song"`
		songEntry
	}{songEntry: entry}
	data, err := xml.Marshal(wrapped)
	if err != nil {
		t.Fatalf("marshaling XML: %v", err)
	}
	var decoded struct {
		Track      int `xml:"track,attr"`
		DiscNumber int `xml:"discNumber,attr"`
	}
	if err := xml.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshaling XML: %v", err)
	}
	if decoded.Track != 4 || decoded.DiscNumber != 2 {
		t.Errorf("XML track/discNumber = %d/%d, want 4/2", decoded.Track, decoded.DiscNumber)
	}
}

func TestNewSongEntryReplayGain(t *testing.T) {
	baseTrack := sqlc.Track{
		ID:     mustTestUUID(t, "11111111-1111-1111-1111-111111111111"),
		Title:  "Song",
		Format: "flac",
	}

	t.Run("valid value serialized in JSON and XML", func(t *testing.T) {
		track := baseTrack
		track.ReplayGainTrackDb = pgtype.Float8{Float64: -3.25, Valid: true}
		entry := newSongEntry(track, sqlc.Album{}, sqlc.Artist{}, nil, "", entryAnnotations{})

		fields := marshalJSONFields(t, entry)
		rg, ok := fields["replayGain"].(map[string]any)
		if !ok {
			t.Fatalf("replayGain = %T (%v), want object", fields["replayGain"], fields["replayGain"])
		}
		assertJSONFields(t, rg, []string{"trackGain"})
		if got := rg["trackGain"]; got != -3.25 {
			t.Errorf("trackGain = %v, want -3.25", got)
		}

		wrapped := struct {
			XMLName xml.Name `xml:"song"`
			songEntry
		}{songEntry: entry}
		data, err := xml.Marshal(wrapped)
		if err != nil {
			t.Fatalf("marshaling XML: %v", err)
		}
		var decoded struct {
			ReplayGain *struct {
				TrackGain *float64 `xml:"trackGain,attr"`
			} `xml:"replayGain"`
		}
		if err := xml.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("unmarshaling XML: %v", err)
		}
		if decoded.ReplayGain == nil || decoded.ReplayGain.TrackGain == nil || *decoded.ReplayGain.TrackGain != -3.25 {
			t.Errorf("XML replayGain = %+v, want trackGain=-3.25", decoded.ReplayGain)
		}
	})

	t.Run("zero gain is kept", func(t *testing.T) {
		track := baseTrack
		track.ReplayGainTrackDb = pgtype.Float8{Float64: 0.0, Valid: true}
		entry := newSongEntry(track, sqlc.Album{}, sqlc.Artist{}, nil, "", entryAnnotations{})

		fields := marshalJSONFields(t, entry)
		rg, ok := fields["replayGain"].(map[string]any)
		if !ok {
			t.Fatalf("replayGain omitted for 0.0 gain: %+v", fields)
		}
		assertJSONFields(t, rg, []string{"trackGain"})
		if got := rg["trackGain"]; got != float64(0) {
			t.Errorf("trackGain = %v, want 0", got)
		}
	})

	for _, tc := range []struct {
		name string
		gain pgtype.Float8
	}{
		{"null", pgtype.Float8{}},
		{"pos_inf", pgtype.Float8{Float64: math.Inf(1), Valid: true}},
		{"neg_inf", pgtype.Float8{Float64: math.Inf(-1), Valid: true}},
		{"nan", pgtype.Float8{Float64: math.NaN(), Valid: true}},
	} {
		t.Run("omitted for "+tc.name, func(t *testing.T) {
			track := baseTrack
			track.ReplayGainTrackDb = tc.gain
			entry := newSongEntry(track, sqlc.Album{}, sqlc.Artist{}, nil, "", entryAnnotations{})

			fields := marshalJSONFields(t, entry)
			if _, ok := fields["replayGain"]; ok {
				t.Errorf("JSON replayGain should be omitted for %s, got %v", tc.name, fields["replayGain"])
			}

			wrapped := struct {
				XMLName xml.Name `xml:"song"`
				songEntry
			}{songEntry: entry}
			data, err := xml.Marshal(wrapped)
			if err != nil {
				t.Fatalf("marshaling XML: %v", err)
			}
			var decoded struct {
				ReplayGain *struct{} `xml:"replayGain"`
			}
			if err := xml.Unmarshal(data, &decoded); err != nil {
				t.Fatalf("unmarshaling XML: %v", err)
			}
			if decoded.ReplayGain != nil {
				t.Errorf("XML replayGain should be omitted for %s", tc.name)
			}
		})
	}
}

func TestNewSongEntryBitRateTruncatesBpsToKbps(t *testing.T) {
	track := sqlc.Track{
		ID:      mustTestUUID(t, "11111111-1111-1111-1111-111111111111"),
		Title:   "Song",
		Format:  "flac",
		BitRate: 320999,
	}
	entry := newSongEntry(track, sqlc.Album{}, sqlc.Artist{}, nil, "", entryAnnotations{})
	if entry.BitRate != 320 {
		t.Errorf("bitRate = %d, want 320 (truncated from 320999 bps)", entry.BitRate)
	}
}

func mustTestUUID(t *testing.T, value string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := id.Scan(value); err != nil {
		t.Fatalf("scanning UUID %q: %v", value, err)
	}
	return id
}

func marshalJSONFields(t *testing.T, value any) map[string]any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshaling JSON: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("unmarshaling JSON: %v", err)
	}
	return fields
}

func assertJSONFields(t *testing.T, fields map[string]any, want []string) {
	t.Helper()
	got := make([]string, 0, len(fields))
	for field := range fields {
		got = append(got, field)
	}
	sort.Strings(got)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("JSON fields = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("JSON fields = %v, want %v", got, want)
		}
	}
}

func assertXMLAttrs(t *testing.T, attrs []xml.Attr, want []string) {
	t.Helper()
	got := make([]string, 0, len(attrs))
	for _, attr := range attrs {
		got = append(got, attr.Name.Local)
	}
	sort.Strings(got)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("XML attributes = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("XML attributes = %v, want %v", got, want)
		}
	}
}
