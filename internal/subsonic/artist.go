package subsonic

import (
	"context"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
)

const unknownArtistIndex = "#"

// artistIndexName returns the browse index bucket for an artist name. Only
// the first rune is inspected so non-ASCII names keep their own letter
// instead of being split mid-encoding; anything that doesn't start with a
// letter (including an empty name) goes into the catch-all bucket.
func artistIndexName(name string) string {
	r, _ := utf8.DecodeRuneInString(name)
	if !unicode.IsLetter(r) {
		return unknownArtistIndex
	}
	return string(unicode.ToUpper(r))
}

// newArtistEntry is the single place artist rows become OpenSubsonic
// entries, so getArtists, getArtist, search3 and getStarred2 always expose
// the same fields.
func newArtistEntry(id pgtype.UUID, name, imageURL string, albumCount int, starred *time.Time, userRating int) artistEntry {
	entry := artistEntry{
		ID:         id.String(),
		Name:       name,
		AlbumCount: albumCount,
		Starred:    starred,
		UserRating: userRating,
	}
	if imageURL != "" {
		entry.CoverArt = id.String()
		entry.ArtistImageUrl = imageURL
	}
	return entry
}

// albumCountsByArtistIDs loads album counts for a batch of artists in a single
// query so list endpoints match getArtist (albums.artist_id = artist).
func (h *Handler) albumCountsByArtistIDs(ctx context.Context, ids []pgtype.UUID) (map[string]int, error) {
	counts := make(map[string]int, len(ids))
	if len(ids) == 0 {
		return counts, nil
	}
	rows, err := h.Queries.CountAlbumsByArtistIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		counts[row.ArtistID.String()] = int(row.AlbumCount)
	}
	return counts, nil
}
