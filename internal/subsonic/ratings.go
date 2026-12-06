package subsonic

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

// ratingsByType loads all of a user's ratings for one item type up front, so
// list handlers never issue one lookup per item.
func (h *Handler) ratingsByType(ctx context.Context, userID pgtype.UUID, itemType string) (map[string]int, error) {
	rows, err := h.Queries.ListRatingsByType(ctx, sqlc.ListRatingsByTypeParams{
		UserID:   userID,
		ItemType: itemType,
	})
	if err != nil {
		return nil, err
	}
	ratings := make(map[string]int, len(rows))
	for _, row := range rows {
		ratings[row.ItemID.String()] = int(row.Rating)
	}
	return ratings, nil
}

func ratingFor(ratings map[string]int, id string) int {
	return ratings[id]
}

// userRating reads a single rating and treats "not rated" as zero.
func (h *Handler) userRating(ctx context.Context, userID pgtype.UUID, itemType string, itemID pgtype.UUID) int {
	rating, err := h.Queries.GetRating(ctx, sqlc.GetRatingParams{
		UserID:   userID,
		ItemType: itemType,
		ItemID:   itemID,
	})
	if err != nil {
		return 0
	}
	return int(rating)
}

func (h *Handler) SetRatingHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	ratingParam := param(r, "rating")
	if ratingParam == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: rating")
		return
	}

	rating, err := strconv.Atoi(ratingParam)
	if err != nil || rating < 0 || rating > 5 {
		writeError(w, r, rest.CodeGeneric, "invalid rating")
		return
	}

	itemType, err := h.ratingItemType(r.Context(), id)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	if itemType == "" {
		writeError(w, r, rest.CodeDataNotFound, "item not found")
		return
	}

	if rating == 0 {
		err = h.Queries.RemoveRating(r.Context(), sqlc.RemoveRatingParams{
			UserID:   user.ID,
			ItemType: itemType,
			ItemID:   id,
		})
	} else {
		err = h.Queries.SetRating(r.Context(), sqlc.SetRatingParams{
			UserID:   user.ID,
			ItemType: itemType,
			ItemID:   id,
			Rating:   int16(rating),
		})
	}
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

// ratingItemType resolves which kind of item an id belongs to. The Subsonic
// API gives setRating a single id parameter but allows songs, albums and
// artists, so the table has to be probed rather than passed in.
func (h *Handler) ratingItemType(ctx context.Context, id pgtype.UUID) (string, error) {
	if _, err := h.Queries.GetTrack(ctx, id); err == nil {
		return "track", nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if _, err := h.Queries.GetAlbum(ctx, id); err == nil {
		return "album", nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if _, err := h.Queries.GetArtist(ctx, id); err == nil {
		return "artist", nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	return "", nil
}
