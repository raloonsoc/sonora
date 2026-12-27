package subsonic

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

func (h *Handler) ScrobbleHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	rawIDs := params(r, "id")
	if len(rawIDs) == 0 {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: id")
		return
	}

	ids, ok := uuidParams(w, r, "id")
	if !ok {
		return
	}

	timeParams := params(r, "time")
	playedAts := make([]pgtype.Timestamptz, len(ids))
	for i := range ids {
		if i >= len(timeParams) || timeParams[i] == "" {
			continue
		}
		ms, err := strconv.ParseInt(timeParams[i], 10, 64)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid time")
			return
		}
		playedAts[i] = pgtype.Timestamptz{Time: time.UnixMilli(ms), Valid: true}
	}

	submission := param(r, "submission") != "false"
	if !submission {
		track, err := h.Queries.GetTrack(r.Context(), ids[0])
		if err != nil {
			writeError(w, r, rest.CodeDataNotFound, "song not found")
			return
		}
		h.noteNowPlayingScrobble(r, track)
		encodeResponse(w, r, newBaseResponse())
		return
	}

	clientName := param(r, "c")
	client := pgtype.Text{String: clientName, Valid: clientName != ""}
	now := time.Now().UTC()

	for i, id := range ids {
		playedAt := playedAts[i]
		if err := h.Queries.ScrobbleTrack(r.Context(), sqlc.ScrobbleTrackParams{
			PlayedAt: playedAt,
			ID:       id,
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		track, err := h.Queries.GetTrack(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		artist, err := h.Queries.GetArtist(r.Context(), track.ArtistID)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		album, err := h.Queries.GetAlbum(r.Context(), track.AlbumID)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		eventTime := now
		if playedAt.Valid {
			eventTime = playedAt.Time
		}

		if err := h.Queries.InsertPlayEvent(r.Context(), sqlc.InsertPlayEventParams{
			UserID:          user.ID,
			TrackID:         track.ID,
			Title:           track.Title,
			ArtistName:      artist.Name,
			AlbumName:       album.Title,
			Genre:           pgtype.Text{String: track.Genre, Valid: track.Genre != ""},
			DurationSeconds: track.DurationSeconds,
			PlayedAt:        pgtype.Timestamptz{Time: eventTime, Valid: true},
			Client:          client,
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
	}

	encodeResponse(w, r, newBaseResponse())
}
