package subsonic

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type scrobbleEntry struct {
	id       pgtype.UUID
	playedAt pgtype.Timestamptz
}

// parseScrobbleTime parses a Subsonic time parameter. Some clients send Unix
// seconds instead of milliseconds or bogus clocks, so values below 1e11 are
// treated as seconds and negative or far-future (>24h) values fall back to now.
func parseScrobbleTime(raw string, now time.Time) (pgtype.Timestamptz, error) {
	val, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return pgtype.Timestamptz{}, err
	}
	if val < 0 {
		return pgtype.Timestamptz{}, nil
	}
	var t time.Time
	if val < 1e11 {
		t = time.Unix(val, 0).UTC()
	} else {
		t = time.UnixMilli(val).UTC()
	}
	if t.After(now.Add(24 * time.Hour)) {
		return pgtype.Timestamptz{}, nil
	}
	return pgtype.Timestamptz{Time: t, Valid: true}, nil
}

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

	// Keep submission=false lightweight: only the first id is used for now-playing.
	if param(r, "submission") == "false" {
		id, err := parseUUID(rawIDs[0])
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid id")
			return
		}
		track, err := h.Queries.GetTrack(r.Context(), id)
		if err != nil {
			writeError(w, r, rest.CodeDataNotFound, "song not found")
			return
		}
		h.noteNowPlayingScrobble(r, track)
		encodeResponse(w, r, newBaseResponse())
		return
	}

	ids, ok := uuidParams(w, r, "id")
	if !ok {
		return
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	timeParams := params(r, "time")
	entries := make([]scrobbleEntry, len(ids))
	for i, id := range ids {
		var playedAt pgtype.Timestamptz
		if i < len(timeParams) && timeParams[i] != "" {
			parsed, err := parseScrobbleTime(timeParams[i], now)
			if err != nil {
				writeError(w, r, rest.CodeGeneric, "invalid time")
				return
			}
			playedAt = parsed
		}
		entries[i] = scrobbleEntry{id: id, playedAt: playedAt}
	}

	// Sort by track id to avoid row-lock deadlocks when concurrent batches overlap.
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].id.String() < entries[j].id.String()
	})

	if h.DB == nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	q := h.Queries.WithTx(tx)
	clientName := param(r, "c")
	client := pgtype.Text{String: clientName, Valid: clientName != ""}

	for i, entry := range entries {
		track, err := q.GetTrack(r.Context(), entry.id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		artist, err := q.GetArtist(r.Context(), track.ArtistID)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		album, err := q.GetAlbum(r.Context(), track.AlbumID)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		albumArtistName := artist.Name
		if album.ArtistID != artist.ID {
			albumArtist, err := q.GetArtist(r.Context(), album.ArtistID)
			if err != nil {
				writeError(w, r, rest.CodeGeneric, "internal error")
				return
			}
			albumArtistName = albumArtist.Name
		}

		// Offset untimestamped entries by 1µs (Postgres precision) so repeated ids in one batch all persist.
		eventTime := now.Add(time.Duration(i) * time.Microsecond)
		if entry.playedAt.Valid {
			eventTime = entry.playedAt.Time
		}

		// Insert the event first so duplicate scrobbles do not double-increment play_count.
		inserted, err := q.InsertPlayEvent(r.Context(), sqlc.InsertPlayEventParams{
			UserID:          user.ID,
			TrackID:         track.ID,
			Title:           track.Title,
			ArtistName:      artist.Name,
			AlbumName:       album.Title,
			AlbumArtistName: albumArtistName,
			Genre:           pgtype.Text{String: track.Genre, Valid: track.Genre != ""},
			DurationSeconds: track.DurationSeconds,
			PlayedAt:        pgtype.Timestamptz{Time: eventTime, Valid: true},
			Client:          client,
		})
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		if inserted == 0 {
			continue
		}

		if err := q.ScrobbleTrack(r.Context(), sqlc.ScrobbleTrackParams{
			PlayedAt: pgtype.Timestamptz{Time: eventTime, Valid: true},
			ID:       entry.id,
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}
