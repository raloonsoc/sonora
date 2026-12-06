package subsonic

import (
	"encoding/json"
	"encoding/xml"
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
		BitRate:         320,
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

	unstarred := marshalJSONFields(t, newSongEntry(track, album, artist, artists, "Display", entryAnnotations{}))
	assertJSONFields(t, unstarred, []string{
		"id", "parent", "title", "isDir", "isVideo", "type", "albumId", "album",
		"artistId", "artist", "coverArt", "duration", "bitRate", "bitDepth",
		"samplingRate", "channelCount", "track", "year", "genre", "size",
		"discNumber", "suffix", "contentType", "path", "artists", "displayArtist",
	})

	withoutContext := marshalJSONFields(t, newSongEntry(track, sqlc.Album{}, sqlc.Artist{}, nil, "", entryAnnotations{}))
	if withoutContext["album"] != "" || withoutContext["artist"] != "" || withoutContext["coverArt"] != "" {
		t.Errorf("track without album/artist context should not invent metadata: %+v", withoutContext)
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
		"id", "parent", "title", "isDir", "isVideo", "type", "albumId", "album",
		"artistId", "artist", "coverArt", "duration", "bitRate", "bitDepth",
		"samplingRate", "channelCount", "track", "year", "genre", "size",
		"discNumber", "suffix", "contentType", "path", "displayArtist", "starred",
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
		"id", "parent", "title", "isDir", "isVideo", "type", "albumId", "album",
		"artistId", "artist", "coverArt", "duration", "bitRate", "bitDepth",
		"samplingRate", "channelCount", "track", "year", "genre", "size",
		"discNumber", "suffix", "contentType", "path", "displayArtist",
	})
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
