package subsonic

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/streaming"
)

const maxExternalSongs = 20

// canImport reports whether songs from the external source exist for user.
// Playing one writes to the library, hence Subsonic's upload role.
func (h *Handler) canImport(user sqlc.User) bool {
	return h.Importer != nil && (user.IsAdmin || user.UploadRole)
}

// externalSongEntries looks for term in the external source. The source is an
// extra: when it fails, the search still answers with the library's results.
func (h *Handler) externalSongEntries(ctx context.Context, user sqlc.User, term string, limit int) []songEntry {
	// Clients search while the user types, and one letter matches anything.
	if !h.canImport(user) || limit <= 0 || utf8.RuneCountInString(term) < 2 {
		return nil
	}
	songs, err := h.Importer.Search(ctx, term, min(limit, maxExternalSongs))
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("subsonic: searching the external source failed", "error", err)
		}
		return nil
	}
	entries := make([]songEntry, 0, len(songs))
	for _, song := range songs {
		entries = append(entries, newExternalSongEntry(song))
	}
	return entries
}

// newExternalSongEntry has no album or artist ids because those rows only
// exist once the song is imported. CoverArt is set when the source offered
// artwork so clients can display it before playback.
func newExternalSongEntry(song sqlc.ExternalSong) songEntry {
	suffix, contentType := streaming.TrackSuffixAndContentType(song.Format, "")
	coverArt := ""
	if song.CoverUrl != "" {
		coverArt = song.ID.String()
	}
	return songEntry{
		ID:            song.ID.String(),
		Title:         song.Title,
		Type:          "music",
		Album:         song.Album,
		Artist:        song.Artist,
		CoverArt:      coverArt,
		DisplayArtist: song.Artist,
		Duration:      int(song.DurationSeconds),
		BitRate:       int(song.BitRate),
		Suffix:        suffix,
		ContentType:   contentType,
	}
}

// importMissingTrack lets stream and download serve a song that so far only
// exists in the external source. The request waits while it is imported.
func (h *Handler) importMissingTrack(r *http.Request, id pgtype.UUID) (sqlc.Track, error) {
	// Public share pages stream without a user and must never import.
	user, ok := userFromContext(r)
	if !ok || !h.canImport(user) {
		return sqlc.Track{}, pgx.ErrNoRows
	}
	if err := h.Importer.Import(r.Context(), id); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) && r.Context().Err() == nil {
			slog.Warn("subsonic: importing song failed", "id", id.String(), "error", err)
		}
		return sqlc.Track{}, err
	}
	return h.Queries.GetTrack(r.Context(), id)
}
