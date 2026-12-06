package subsonic

import (
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

func (h *Handler) ScrobbleHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}

	var playedAt pgtype.Timestamptz

	timeParam := param(r, "time")
	if timeParam != "" {
		ms, err := strconv.ParseInt(timeParam, 10, 64)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid time")
			return
		}
		playedAt = pgtype.Timestamptz{Time: time.UnixMilli(ms), Valid: true}
	}

	var submission = true

	submissionParam := param(r, "submission")
	if submissionParam == "false" {
		submission = false
	}

	if !submission {
		track, err := h.Queries.GetTrack(r.Context(), id)
		if err != nil {
			writeError(w, r, rest.CodeDataNotFound, "song not found")
			return
		}
		h.noteNowPlayingScrobble(r, track)
		encodeResponse(w, r, newBaseResponse())
		return
	}

	if err := h.Queries.ScrobbleTrack(r.Context(), sqlc.ScrobbleTrackParams{
		PlayedAt: playedAt,
		ID:       id,
	}); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	encodeResponse(w, r, newBaseResponse())
}
