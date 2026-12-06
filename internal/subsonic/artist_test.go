package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestArtistIndexName(t *testing.T) {
	tests := []struct {
		name   string
		wanted string
	}{
		{"Zebra", "Z"},
		{"apple sauce", "A"},
		{"Ñandú", "Ñ"},
		{"  Leading space", unknownArtistIndex},
		{"42", unknownArtistIndex},
		{"", unknownArtistIndex},
	}

	for _, tt := range tests {
		if got := artistIndexName(tt.name); got != tt.wanted {
			t.Errorf("artistIndexName(%q) = %q, want %q", tt.name, got, tt.wanted)
		}
	}
}

func TestNewArtistEntry(t *testing.T) {
	var id pgtype.UUID
	if err := id.Scan("11111111-1111-1111-1111-111111111111"); err != nil {
		t.Fatalf("building test id: %v", err)
	}
	starred := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)

	withImage := newArtistEntry(id, "Artist", "https://example.com/artist.jpg", 3, &starred, 4)
	if withImage.ID != id.String() {
		t.Errorf("id = %q, want %q", withImage.ID, id.String())
	}
	if withImage.CoverArt != id.String() {
		t.Errorf("coverArt = %q, want %q when the artist has an image", withImage.CoverArt, id.String())
	}
	if withImage.ArtistImageUrl != "https://example.com/artist.jpg" {
		t.Errorf("artistImageUrl = %q, want the image URL", withImage.ArtistImageUrl)
	}
	if withImage.AlbumCount != 3 {
		t.Errorf("albumCount = %d, want 3", withImage.AlbumCount)
	}
	if withImage.Starred == nil || !withImage.Starred.Equal(starred) {
		t.Errorf("starred = %v, want %v", withImage.Starred, starred)
	}

	withoutImage := newArtistEntry(id, "Artist", "", 0, nil, 0)
	if withoutImage.CoverArt != "" {
		t.Errorf("coverArt = %q, want empty when the artist has no image", withoutImage.CoverArt)
	}
	if withoutImage.ArtistImageUrl != "" {
		t.Errorf("artistImageUrl = %q, want empty when the artist has no image", withoutImage.ArtistImageUrl)
	}
	if withoutImage.Starred != nil {
		t.Errorf("starred = %v, want nil for an unstarred artist", withoutImage.Starred)
	}
}

// getArtist embeds artistEntry rather than repeating its fields, so pin the
// wire shape for both encoders: the embedded fields must still arrive as
// artist attributes, with the album list untouched.
func TestArtistWithAlbumsResponse_MarshalShape(t *testing.T) {
	var id pgtype.UUID
	if err := id.Scan("11111111-1111-1111-1111-111111111111"); err != nil {
		t.Fatalf("building test id: %v", err)
	}
	starred := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	resp := artistWithAlbumsSubsonicResponse{
		baseResponse: newBaseResponse(),
		Artist: artistWithAlbums{
			artistEntry: newArtistEntry(id, "Artist", "https://example.com/artist.jpg", 1, &starred, 0),
			Album:       []albumEntry{{ID: "album-1", Name: "Album One"}},
		},
	}

	jsonBody, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshaling JSON: %v", err)
	}
	var jsonShape struct {
		Artist map[string]any `json:"artist"`
	}
	if err := json.Unmarshal(jsonBody, &jsonShape); err != nil {
		t.Fatalf("unmarshaling JSON: %v", err)
	}
	artist := jsonShape.Artist
	if _, nested := artist["artistEntry"]; nested {
		t.Error("embedded artistEntry must be flattened into the artist object")
	}
	for _, key := range []string{"id", "name", "coverArt", "artistImageUrl", "albumCount", "starred"} {
		if _, present := artist[key]; !present {
			t.Errorf("JSON artist is missing %q: %s", key, jsonBody)
		}
	}
	if artist["id"] != id.String() || artist["name"] != "Artist" {
		t.Errorf("JSON artist id/name = %v/%v, want %q/%q", artist["id"], artist["name"], id.String(), "Artist")
	}
	if artist["coverArt"] != id.String() || artist["artistImageUrl"] != "https://example.com/artist.jpg" {
		t.Errorf("JSON artist coverArt/artistImageUrl = %v/%v", artist["coverArt"], artist["artistImageUrl"])
	}
	albums, ok := artist["album"].([]any)
	if !ok || len(albums) != 1 {
		t.Fatalf("JSON album list = %v, want one entry", artist["album"])
	}

	xmlBody, err := xml.Marshal(resp)
	if err != nil {
		t.Fatalf("marshaling XML: %v", err)
	}
	var xmlShape struct {
		Artist struct {
			ID             string `xml:"id,attr"`
			Name           string `xml:"name,attr"`
			CoverArt       string `xml:"coverArt,attr"`
			ArtistImageUrl string `xml:"artistImageUrl,attr"`
			AlbumCount     int    `xml:"albumCount,attr"`
			Starred        string `xml:"starred,attr"`
			Album          []struct {
				ID string `xml:"id,attr"`
			} `xml:"album"`
		} `xml:"artist"`
	}
	if err := xml.Unmarshal(xmlBody, &xmlShape); err != nil {
		t.Fatalf("unmarshaling XML: %v\nbody: %s", err, xmlBody)
	}
	got := xmlShape.Artist
	if got.ID != id.String() || got.Name != "Artist" {
		t.Errorf("XML artist id/name = %q/%q, want %q/%q", got.ID, got.Name, id.String(), "Artist")
	}
	if got.CoverArt != id.String() || got.ArtistImageUrl != "https://example.com/artist.jpg" {
		t.Errorf("XML artist coverArt/artistImageUrl = %q/%q", got.CoverArt, got.ArtistImageUrl)
	}
	if got.AlbumCount != 1 || got.Starred == "" {
		t.Errorf("XML artist albumCount/starred = %d/%q, want 1/non-empty", got.AlbumCount, got.Starred)
	}
	if len(got.Album) != 1 || got.Album[0].ID != "album-1" {
		t.Errorf("XML album list = %+v, want one entry with id album-1", got.Album)
	}
}
