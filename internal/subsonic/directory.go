package subsonic

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type directorySubsonicResponse struct {
	baseResponse
	Directory directoryElement `json:"directory" xml:"directory"`
}

type directoryElement struct {
	ID         string     `json:"id" xml:"id,attr"`
	Parent     string     `json:"parent,omitempty" xml:"parent,attr,omitempty"`
	Name       string     `json:"name" xml:"name,attr"`
	Starred    *time.Time `json:"starred,omitempty" xml:"starred,attr,omitempty"`
	UserRating int        `json:"userRating,omitempty" xml:"userRating,attr,omitempty"`
	PlayCount  int        `json:"playCount,omitempty" xml:"playCount,attr,omitempty"`
	Child      []any      `json:"child,omitempty" xml:"child"`
}

// GetMusicDirectoryHandler emulates Subsonic's folder tree over the ID3
// model: the music folder contains artists, an artist contains albums and an
// album contains its songs. Child is heterogeneous because a directory can
// hold either folders (legacyChild) or songs (songEntry).
func (h *Handler) GetMusicDirectoryHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	idParam := param(r, "id")
	if idParam == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: id")
		return
	}

	if idParam == "1" {
		h.musicFolderDirectory(w, r, user)
		return
	}

	id, err := parseUUID(idParam)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "invalid id")
		return
	}

	artist, err := h.Queries.GetArtist(r.Context(), id)
	if err == nil {
		h.artistDirectory(w, r, user, artist)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	album, err := h.Queries.GetAlbumWithStats(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, rest.CodeDataNotFound, "directory not found")
		return
	}
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	h.albumDirectory(w, r, user, album)
}

func (h *Handler) musicFolderDirectory(w http.ResponseWriter, r *http.Request, user sqlc.User) {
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

	children := make([]any, 0, len(artists))
	for _, artist := range artists {
		entry := newArtistEntry(
			artist.ID, artist.Name, artist.ImageUrl, 0,
			starredAt(starred, artist.ID.String()), ratingFor(ratings, artist.ID.String()),
		)
		children = append(children, legacyArtistChild(entry))
	}

	encodeResponse(w, r, directorySubsonicResponse{
		baseResponse: newBaseResponse(),
		Directory:    directoryElement{ID: "1", Name: "Music", Child: children},
	})
}

func (h *Handler) artistDirectory(w http.ResponseWriter, r *http.Request, user sqlc.User, artist sqlc.Artist) {
	albums, err := h.Queries.ListAlbumsByArtist(r.Context(), artist.ID)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	albumStars, err := h.starredItemTimes(r.Context(), user.ID, "album")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	albumRatings, err := h.ratingsByType(r.Context(), user.ID, "album")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	artistStars, err := h.starredItemTimes(r.Context(), user.ID, "artist")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	children := make([]any, 0, len(albums))
	for _, album := range albums {
		year := 0
		if album.ReleaseYear.Valid {
			year = int(album.ReleaseYear.Int32)
		}
		children = append(children, legacyChild{
			ID:         album.ID.String(),
			Parent:     artist.ID.String(),
			Title:      album.Title,
			Album:      album.Title,
			Name:       album.Title,
			IsDir:      true,
			CoverArt:   album.ID.String(),
			Created:    &album.CreatedAt.Time,
			ArtistID:   artist.ID.String(),
			Artist:     artist.Name,
			Year:       year,
			Starred:    starredAt(albumStars, album.ID.String()),
			UserRating: ratingFor(albumRatings, album.ID.String()),
		})
	}

	encodeResponse(w, r, directorySubsonicResponse{
		baseResponse: newBaseResponse(),
		Directory: directoryElement{
			ID:         artist.ID.String(),
			Parent:     "1",
			Name:       artist.Name,
			Starred:    starredAt(artistStars, artist.ID.String()),
			UserRating: h.userRating(r.Context(), user.ID, "artist", artist.ID),
			Child:      children,
		},
	})
}

func (h *Handler) albumDirectory(w http.ResponseWriter, r *http.Request, user sqlc.User, album sqlc.GetAlbumWithStatsRow) {
	artist, err := h.Queries.GetArtist(r.Context(), album.ArtistID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, rest.CodeDataNotFound, "artist not found")
		return
	}
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	tracks, err := h.Queries.ListTracksByAlbum(r.Context(), album.ID)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	albumStars, err := h.starredItemTimes(r.Context(), user.ID, "album")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	songs, err := h.songEntries(r.Context(), user.ID, tracks)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	children := make([]any, 0, len(songs))
	for _, song := range songs {
		children = append(children, song)
	}

	encodeResponse(w, r, directorySubsonicResponse{
		baseResponse: newBaseResponse(),
		Directory: directoryElement{
			ID:         album.ID.String(),
			Parent:     artist.ID.String(),
			Name:       album.Title,
			Starred:    starredAt(albumStars, album.ID.String()),
			UserRating: h.userRating(r.Context(), user.ID, "album", album.ID),
			PlayCount:  int(album.PlayCount),
			Child:      children,
		},
	})
}
