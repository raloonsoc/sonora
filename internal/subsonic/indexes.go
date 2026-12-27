package subsonic

import (
	"net/http"
	"sort"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/rest"
)

// Sonora has a single music folder (see GetMusicFolders), so every artist in
// the index belongs to it.
const ignoredArticles = "The El La Los Las Le Les"

type indexesSubsonicResponse struct {
	baseResponse
	Indexes indexesElement `json:"indexes" xml:"indexes"`
}

type indexesElement struct {
	IgnoredArticles string         `json:"ignoredArticles" xml:"ignoredArticles,attr"`
	LastModified    int64          `json:"lastModified" xml:"lastModified,attr"`
	Index           []artistsIndex `json:"index,omitempty" xml:"index"`
}

func (h *Handler) GetIndexesHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	artists, err := h.Queries.ListArtists(r.Context())
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	starred, err := h.starredItemTimes(r.Context(), user.ID, "artist")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	ratings, err := h.ratingsByType(r.Context(), user.ID, "artist")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	artistIDs := make([]pgtype.UUID, len(artists))
	for i, artist := range artists {
		artistIDs[i] = artist.ID
	}
	albumCounts, err := h.albumCountsByArtistIDs(r.Context(), artistIDs)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	grouped := make(map[string][]artistEntry)
	for _, artist := range artists {
		letter := artistIndexName(artist.Name)
		grouped[letter] = append(grouped[letter], newArtistEntry(
			artist.ID, artist.Name, artist.ImageUrl, albumCounts[artist.ID.String()],
			starredAt(starred, artist.ID.String()), ratingFor(ratings, artist.ID.String()),
		))
	}
	letters := make([]string, 0, len(grouped))
	for letter := range grouped {
		letters = append(letters, letter)
	}
	sort.Strings(letters)

	index := make([]artistsIndex, 0, len(letters))
	for _, letter := range letters {
		index = append(index, artistsIndex{Name: letter, Artists: grouped[letter]})
	}

	lastModified, err := h.Queries.GetLibraryLastModified(r.Context())
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, indexesSubsonicResponse{
		baseResponse: newBaseResponse(),
		Indexes: indexesElement{
			IgnoredArticles: ignoredArticles,
			LastModified:    lastModified.Time.UnixMilli(),
			Index:           index,
		},
	})
}
