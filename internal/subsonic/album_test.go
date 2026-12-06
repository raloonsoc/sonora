package subsonic

import (
	"encoding/xml"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

func TestNewAlbumEntryJSONShape(t *testing.T) {
	starred := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	created := time.Date(2023, 2, 3, 4, 5, 6, 0, time.UTC)
	album := sqlc.Album{
		ID:          mustTestUUID(t, "22222222-2222-2222-2222-222222222222"),
		Title:       "Album",
		ArtistID:    mustTestUUID(t, "33333333-3333-3333-3333-333333333333"),
		ReleaseYear: pgtype.Int4{Int32: 2020, Valid: true},
	}

	fields := marshalJSONFields(t, newAlbumEntry(album, "Artist", 123, 5, created, entryAnnotations{Starred: &starred}))
	assertJSONFields(t, fields, []string{
		"album", "artist", "artistId", "coverArt", "created", "duration", "id", "name", "songCount", "starred",
	})
	if got := fields["id"]; got != album.ID.String() {
		t.Errorf("id = %v, want %q", got, album.ID.String())
	}
	if got := fields["album"]; got != album.Title {
		t.Errorf("album = %v, want %q", got, album.Title)
	}
	if got := fields["artist"]; got != "Artist" {
		t.Errorf("artist = %v, want Artist", got)
	}
	if got := fields["coverArt"]; got != album.ID.String() {
		t.Errorf("coverArt = %v, want %q", got, album.ID.String())
	}
	if got := fields["duration"]; got != float64(123) {
		t.Errorf("duration = %v, want 123", got)
	}
	if got := fields["songCount"]; got != float64(5) {
		t.Errorf("songCount = %v, want 5", got)
	}

	unstarred := marshalJSONFields(t, newAlbumEntry(album, "Artist", 0, 0, created, entryAnnotations{}))
	assertJSONFields(t, unstarred, []string{
		"album", "artist", "artistId", "coverArt", "created", "duration", "id", "name", "songCount",
	})
}

func TestNewAlbumEntryXMLShape(t *testing.T) {
	starred := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	created := time.Date(2023, 2, 3, 4, 5, 6, 0, time.UTC)
	album := sqlc.Album{
		ID:       mustTestUUID(t, "22222222-2222-2222-2222-222222222222"),
		Title:    "Album",
		ArtistID: mustTestUUID(t, "33333333-3333-3333-3333-333333333333"),
	}
	type xmlAlbum struct {
		XMLName xml.Name   `xml:"album"`
		Attrs   []xml.Attr `xml:",any,attr"`
	}
	wrapped := struct {
		XMLName xml.Name `xml:"album"`
		albumEntry
	}{albumEntry: newAlbumEntry(album, "Artist", 123, 5, created, entryAnnotations{Starred: &starred})}

	data, err := xml.Marshal(wrapped)
	if err != nil {
		t.Fatalf("marshaling XML: %v", err)
	}
	var decoded xmlAlbum
	if err := xml.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshaling XML: %v", err)
	}
	assertXMLAttrs(t, decoded.Attrs, []string{
		"album", "artist", "artistId", "coverArt", "created", "duration", "id", "name", "songCount", "starred",
	})

	unstarred := struct {
		XMLName xml.Name `xml:"album"`
		albumEntry
	}{albumEntry: newAlbumEntry(album, "Artist", 0, 0, created, entryAnnotations{})}
	data, err = xml.Marshal(unstarred)
	if err != nil {
		t.Fatalf("marshaling XML: %v", err)
	}
	decoded.Attrs = nil
	if err := xml.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshaling XML: %v", err)
	}
	assertXMLAttrs(t, decoded.Attrs, []string{
		"album", "artist", "artistId", "coverArt", "created", "duration", "id", "name", "songCount",
	})
}
