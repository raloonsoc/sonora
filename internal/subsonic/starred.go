package subsonic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type starred2SubsonicResponse struct {
	baseResponse
	Starred2 starred2Element `json:"starred2" xml:"starred2"`
}

type starred2Element struct {
	Artist []artistEntry `json:"artist,omitempty" xml:"artist"`
	Album  []albumEntry  `json:"album,omitempty" xml:"album"`
	Song   []songEntry   `json:"song,omitempty" xml:"song"`
}

type starredSubsonicResponse struct {
	baseResponse
	Starred starredElement `json:"starred" xml:"starred"`
}

type starredElement struct {
	Artist []artistEntry `json:"artist,omitempty" xml:"artist"`
	Album  []legacyChild `json:"album,omitempty" xml:"album"`
	Song   []songEntry   `json:"song,omitempty" xml:"song"`
}

type starredRows struct {
	trackIDs []pgtype.UUID
	albums   []sqlc.ListStarredAlbumsRow
	artists  []sqlc.ListStarredArtistsRow
}

func (h *Handler) StarHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	if err := starOrUnstar(r, h, user.ID, true); err != nil {
		writeStarError(w, r, err)
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) UnstarHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	if err := starOrUnstar(r, h, user.ID, false); err != nil {
		writeStarError(w, r, err)
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

func writeStarError(w http.ResponseWriter, r *http.Request, err error) {
	message := "internal error"
	if errors.Is(err, errInvalidID) {
		message = err.Error()
	}
	writeError(w, r, rest.CodeGeneric, message)
}

func starOrUnstar(r *http.Request, h *Handler, userID pgtype.UUID, star bool) error {
	groups := map[string]string{
		"id":       "track",
		"albumId":  "album",
		"artistId": "artist",
	}

	for param, itemType := range groups {
		for _, idStr := range params(r, param) {
			itemID, err := parseUUID(idStr)
			if err != nil {
				return fmt.Errorf("%w: %s", errInvalidID, param)
			}

			if star {
				if err := h.Queries.StarItem(r.Context(), sqlc.StarItemParams{
					UserID:   userID,
					ItemType: itemType,
					ItemID:   itemID,
				}); err != nil {
					return err
				}
			} else {
				if err := h.Queries.UnstarItem(r.Context(), sqlc.UnstarItemParams{
					UserID:   userID,
					ItemType: itemType,
					ItemID:   itemID,
				}); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func (h *Handler) listStarred(ctx context.Context, userID pgtype.UUID) (starredRows, error) {
	var rows starredRows
	var err error

	rows.trackIDs, err = h.Queries.ListStarredTrackIDs(ctx, userID)
	if err != nil {
		return rows, err
	}
	rows.albums, err = h.Queries.ListStarredAlbums(ctx, userID)
	if err != nil {
		return rows, err
	}
	rows.artists, err = h.Queries.ListStarredArtists(ctx, userID)
	if err != nil {
		return rows, err
	}
	return rows, nil
}

func (h *Handler) starredSongEntries(ctx context.Context, userID pgtype.UUID, ids []pgtype.UUID) ([]songEntry, error) {
	tracks, err := h.tracksByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	return h.songEntries(ctx, userID, tracks)
}

func (h *Handler) GetStarred2Handler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	rows, err := h.listStarred(r.Context(), user.ID)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	albumRatings, artistRatings, err := h.starredRatings(r.Context(), user.ID)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	songs, err := h.starredSongEntries(r.Context(), user.ID, rows.trackIDs)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	albums := make([]albumEntry, 0, len(rows.albums))
	for _, a := range rows.albums {
		artist, err := h.Queries.GetArtist(r.Context(), a.ArtistID)
		if err != nil {
			continue
		}
		album := sqlc.Album{
			ID:           a.ID,
			Title:        a.Title,
			ArtistID:     a.ArtistID,
			ReleaseYear:  a.ReleaseYear,
			CoverArtPath: a.CoverArtPath,
			CreatedAt:    a.CreatedAt,
		}
		albums = append(albums, newAlbumEntry(album, artist.Name, int(a.DurationSeconds), int(a.SongCount), a.CreatedAt.Time, entryAnnotations{
			Starred:    &a.StarredAt.Time,
			UserRating: ratingFor(albumRatings, a.ID.String()),
		}))
	}

	artistIDs := make([]pgtype.UUID, len(rows.artists))
	for i, a := range rows.artists {
		artistIDs[i] = a.ID
	}
	albumCounts, err := h.albumCountsByArtistIDs(r.Context(), artistIDs)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	artists := make([]artistEntry, 0, len(rows.artists))
	for _, a := range rows.artists {
		artists = append(artists, newArtistEntry(
			a.ID, a.Name, a.ImageUrl, albumCounts[a.ID.String()], &a.StarredAt.Time, ratingFor(artistRatings, a.ID.String()),
		))
	}

	encodeResponse(w, r, starred2SubsonicResponse{
		baseResponse: newBaseResponse(),
		Starred2: starred2Element{
			Artist: artists,
			Album:  albums,
			Song:   songs,
		},
	})
}

// GetStarredHandler is the pre-ID3 getStarred flavour: the same favourites,
// with albums in the legacy Child shape.
func (h *Handler) GetStarredHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	rows, err := h.listStarred(r.Context(), user.ID)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	albumRatings, artistRatings, err := h.starredRatings(r.Context(), user.ID)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	songs, err := h.starredSongEntries(r.Context(), user.ID, rows.trackIDs)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	albums := make([]legacyChild, 0, len(rows.albums))
	for _, a := range rows.albums {
		artist, err := h.Queries.GetArtist(r.Context(), a.ArtistID)
		if err != nil {
			continue
		}
		year := 0
		if a.ReleaseYear.Valid {
			year = int(a.ReleaseYear.Int32)
		}
		albums = append(albums, legacyChild{
			ID:         a.ID.String(),
			Parent:     a.ArtistID.String(),
			Title:      a.Title,
			Album:      a.Title,
			Name:       a.Title,
			IsDir:      true,
			CoverArt:   a.ID.String(),
			SongCount:  int(a.SongCount),
			Created:    &a.CreatedAt.Time,
			Duration:   int(a.DurationSeconds),
			PlayCount:  int(a.PlayCount),
			ArtistID:   a.ArtistID.String(),
			Artist:     artist.Name,
			Year:       year,
			Genre:      a.Genre,
			Starred:    &a.StarredAt.Time,
			UserRating: ratingFor(albumRatings, a.ID.String()),
		})
	}

	artistIDs := make([]pgtype.UUID, len(rows.artists))
	for i, a := range rows.artists {
		artistIDs[i] = a.ID
	}
	albumCounts, err := h.albumCountsByArtistIDs(r.Context(), artistIDs)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	artists := make([]artistEntry, 0, len(rows.artists))
	for _, a := range rows.artists {
		artists = append(artists, newArtistEntry(
			a.ID, a.Name, a.ImageUrl, albumCounts[a.ID.String()], &a.StarredAt.Time, ratingFor(artistRatings, a.ID.String()),
		))
	}

	encodeResponse(w, r, starredSubsonicResponse{
		baseResponse: newBaseResponse(),
		Starred: starredElement{
			Artist: artists,
			Album:  albums,
			Song:   songs,
		},
	})
}

func (h *Handler) starredRatings(ctx context.Context, userID pgtype.UUID) (album, artist map[string]int, err error) {
	album, err = h.ratingsByType(ctx, userID, "album")
	if err != nil {
		return nil, nil, err
	}
	artist, err = h.ratingsByType(ctx, userID, "artist")
	if err != nil {
		return nil, nil, err
	}
	return album, artist, nil
}

// starredItemTimes fetches a user's starred ids of one type in a single
// query, so list handlers don't do one lookup per item.
func (h *Handler) starredItemTimes(ctx context.Context, userID pgtype.UUID, itemType string) (map[string]time.Time, error) {
	rows, err := h.Queries.ListStarredItemIDsByType(ctx, sqlc.ListStarredItemIDsByTypeParams{
		UserID:   userID,
		ItemType: itemType,
	})
	if err != nil {
		return nil, err
	}
	times := make(map[string]time.Time, len(rows))
	for _, row := range rows {
		times[row.ItemID.String()] = row.StarredAt.Time
	}
	return times, nil
}

func starredAt(times map[string]time.Time, id string) *time.Time {
	if t, ok := times[id]; ok {
		return &t
	}
	return nil
}
