package subsonic

import (
	"time"
)

// legacyChild is the pre-ID3 Child shape shared by search, search2, getStarred
// and getMusicDirectory. Songs use songEntry, which already carries the full
// Child field set; this type covers the directory-like entries (artists and
// albums) that only populate a subset of those fields.
type legacyChild struct {
	ID         string     `json:"id" xml:"id,attr"`
	Parent     string     `json:"parent,omitempty" xml:"parent,attr,omitempty"`
	Title      string     `json:"title" xml:"title,attr"`
	Album      string     `json:"album,omitempty" xml:"album,attr,omitempty"`
	Name       string     `json:"name,omitempty" xml:"name,attr,omitempty"`
	IsDir      bool       `json:"isDir" xml:"isDir,attr"`
	CoverArt   string     `json:"coverArt,omitempty" xml:"coverArt,attr,omitempty"`
	SongCount  int        `json:"songCount,omitempty" xml:"songCount,attr,omitempty"`
	Created    *time.Time `json:"created,omitempty" xml:"created,attr,omitempty"`
	Duration   int        `json:"duration,omitempty" xml:"duration,attr,omitempty"`
	PlayCount  int        `json:"playCount,omitempty" xml:"playCount,attr,omitempty"`
	ArtistID   string     `json:"artistId,omitempty" xml:"artistId,attr,omitempty"`
	Artist     string     `json:"artist,omitempty" xml:"artist,attr,omitempty"`
	Year       int        `json:"year,omitempty" xml:"year,attr,omitempty"`
	Genre      string     `json:"genre,omitempty" xml:"genre,attr,omitempty"`
	Starred    *time.Time `json:"starred,omitempty" xml:"starred,attr,omitempty"`
	UserRating int        `json:"userRating,omitempty" xml:"userRating,attr,omitempty"`
}

func legacyAlbumChild(album albumEntry) legacyChild {
	return legacyChild{
		ID:         album.ID,
		Parent:     album.ArtistID,
		Title:      album.Name,
		Album:      album.Album,
		Name:       album.Name,
		IsDir:      true,
		CoverArt:   album.CoverArt,
		Duration:   album.Duration,
		ArtistID:   album.ArtistID,
		Artist:     album.Artist,
		Starred:    album.Starred,
		UserRating: album.UserRating,
	}
}

func legacyArtistChild(artist artistEntry) legacyChild {
	return legacyChild{
		ID:         artist.ID,
		Parent:     "1",
		Title:      artist.Name,
		Name:       artist.Name,
		IsDir:      true,
		CoverArt:   artist.CoverArt,
		Starred:    artist.Starred,
		UserRating: artist.UserRating,
	}
}
