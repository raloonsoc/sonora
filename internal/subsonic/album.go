package subsonic

import (
	"time"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

// newAlbumEntry is the single place album rows become OpenSubsonic album
// entries. Duration, song count and creation time come separately because the
// base album row has no stats.
func newAlbumEntry(album sqlc.Album, artistName string, duration, songCount int, created time.Time, annotations entryAnnotations) albumEntry {
	entry := albumEntry{
		Album:      album.Title,
		Name:       album.Title,
		Artist:     artistName,
		Duration:   duration,
		SongCount:  songCount,
		Created:    created,
		Starred:    annotations.Starred,
		UserRating: annotations.UserRating,
	}
	if album.ID.Valid {
		entry.ID = album.ID.String()
		entry.CoverArt = album.ID.String()
	}
	if album.ArtistID.Valid {
		entry.ArtistID = album.ArtistID.String()
	}
	return entry
}
