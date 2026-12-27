package subsonic

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

const foreignKeyViolation = "23503"

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation
}

type playlistsSubsonicResponse struct {
	baseResponse
	Playlists playlistsEntry `json:"playlists" xml:"playlists"`
}

type playlistsEntry struct {
	Playlist []playlistItem `json:"playlist,omitempty" xml:"playlist"`
}

type playlistItem struct {
	ID        string    `json:"id" xml:"id,attr"`
	Name      string    `json:"name" xml:"name,attr"`
	Owner     string    `json:"owner" xml:"owner,attr"`
	Public    bool      `json:"public" xml:"public,attr"`
	Created   time.Time `json:"created" xml:"created,attr"`
	Changed   time.Time `json:"changed" xml:"changed,attr"`
	SongCount int       `json:"songCount" xml:"songCount,attr"`
	Duration  int       `json:"duration" xml:"duration,attr"`
}

type playlistWithSongsSubsonicResponse struct {
	baseResponse
	Playlist playlistWithSongs `json:"playlist" xml:"playlist"`
}

type playlistWithSongs struct {
	ID        string      `json:"id" xml:"id,attr"`
	Name      string      `json:"name" xml:"name,attr"`
	Owner     string      `json:"owner" xml:"owner,attr"`
	Public    bool        `json:"public" xml:"public,attr"`
	Created   time.Time   `json:"created" xml:"created,attr"`
	Changed   time.Time   `json:"changed" xml:"changed,attr"`
	SongCount int         `json:"songCount" xml:"songCount,attr"`
	Duration  int         `json:"duration" xml:"duration,attr"`
	Entry     []songEntry `json:"entry,omitempty" xml:"entry"`
}

func (h *Handler) GetPlaylistsHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	playlists, err := h.Queries.ListPlaylistsByOwner(r.Context(), user.ID)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	items := make([]playlistItem, 0, len(playlists))
	for _, p := range playlists {
		items = append(items, playlistItem{
			ID:        p.ID.String(),
			Name:      p.Name,
			Owner:     user.Username,
			Public:    p.Public,
			Created:   p.CreatedAt.Time,
			Changed:   p.UpdatedAt.Time,
			SongCount: int(p.SongCount),
			Duration:  int(p.DurationSeconds),
		})
	}

	encodeResponse(w, r, playlistsSubsonicResponse{
		baseResponse: newBaseResponse(),
		Playlists:    playlistsEntry{Playlist: items},
	})
}

func (h *Handler) GetPlaylistHandler(w http.ResponseWriter, r *http.Request) {
	playlistId, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}

	playlist, err := h.Queries.GetPlaylist(r.Context(), playlistId)
	if err != nil {
		writeError(w, r, rest.CodeDataNotFound, "playlist not found")
		return
	}

	user, ok := currentUser(w, r)
	if !ok {
		return
	}
	if playlist.OwnerID != user.ID && !playlist.Public {
		writeError(w, r, rest.CodeNotAuthorized, "playlist is not public")
		return
	}

	tracks, err := h.Queries.ListPlaylistTracks(r.Context(), playlistId)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	ids := make([]pgtype.UUID, 0, len(tracks))
	for _, playlistTrack := range tracks {
		ids = append(ids, playlistTrack.TrackID)
	}
	rows, err := h.tracksByIDs(r.Context(), ids)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	totalDuration := 0
	for _, track := range rows {
		totalDuration += int(track.DurationSeconds)
	}
	songs, err := h.songEntries(r.Context(), user.ID, rows)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	encodeResponse(w, r, playlistWithSongsSubsonicResponse{
		baseResponse: newBaseResponse(),
		Playlist: playlistWithSongs{
			ID:        playlist.ID.String(),
			Name:      playlist.Name,
			Owner:     user.Username,
			Public:    playlist.Public,
			Created:   playlist.CreatedAt.Time,
			Changed:   playlist.UpdatedAt.Time,
			SongCount: len(songs),
			Duration:  totalDuration,
			Entry:     songs,
		},
	})

}

func (h *Handler) DeletePlaylistHandler(w http.ResponseWriter, r *http.Request) {
	playlistId, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}

	playlist, err := h.Queries.GetPlaylist(r.Context(), playlistId)
	if err != nil {
		writeError(w, r, rest.CodeDataNotFound, "playlist not found")
		return
	}

	user, ok := currentUser(w, r)
	if !ok {
		return
	}
	if playlist.OwnerID != user.ID {
		writeError(w, r, rest.CodeNotAuthorized, "playlist is not owned by the user")
		return
	}

	if err := h.Queries.DeletePlaylist(r.Context(), playlistId); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) CreatePlaylistHandler(w http.ResponseWriter, r *http.Request) {
	playlistIdParam := param(r, "playlistId")
	nameParam := param(r, "name")
	songIds := params(r, "songId")

	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	// Validate every songId up front so a bad one leaves an existing playlist intact.
	trackIDs := make([]pgtype.UUID, 0, len(songIds))
	for _, sid := range songIds {
		trackId, err := parseUUID(sid)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid songId")
			return
		}
		trackIDs = append(trackIDs, trackId)
	}

	// Checked before creating anything: a create-by-name with an unknown song
	// must not leave an empty playlist behind.
	tracks, err := h.tracksByIDs(r.Context(), trackIDs)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	if len(tracks) != len(trackIDs) {
		writeError(w, r, rest.CodeDataNotFound, "song not found")
		return
	}

	var playlist sqlc.Playlist
	created := false

	if playlistIdParam == "" {
		if nameParam == "" {
			writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: name or playlistId")
			return
		}
		playlist, err = h.Queries.CreatePlaylist(r.Context(), sqlc.CreatePlaylistParams{
			Name:    nameParam,
			OwnerID: user.ID,
			Public:  false,
		})
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
		created = true
	} else {
		playlistId, err := parseUUID(playlistIdParam)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid playlistId")
			return
		}
		playlist, err = h.Queries.GetPlaylist(r.Context(), playlistId)
		if err != nil {
			writeError(w, r, rest.CodeDataNotFound, "playlist not found")
			return
		}
		if playlist.OwnerID != user.ID {
			writeError(w, r, rest.CodeNotAuthorized, "playlist is not owned by the user")
			return
		}
	}

	if playlistIdParam != "" || len(trackIDs) > 0 {
		playlist, err = h.Queries.ReplacePlaylistTracks(r.Context(), sqlc.ReplacePlaylistTracksParams{
			PlaylistID: playlist.ID,
			TrackIds:   trackIDs,
		})
		if err != nil && created {
			// A song deleted between the check above and the insert: drop the
			// playlist we just made rather than leave it empty.
			_ = h.Queries.DeletePlaylist(r.Context(), playlist.ID)
		}
		if isForeignKeyViolation(err) {
			writeError(w, r, rest.CodeDataNotFound, "song not found")
			return
		}
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
	}

	songs, err := h.songEntries(r.Context(), user.ID, tracks)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	duration := 0
	for _, track := range tracks {
		duration += int(track.DurationSeconds)
	}

	encodeResponse(w, r, playlistWithSongsSubsonicResponse{
		baseResponse: newBaseResponse(),
		Playlist: playlistWithSongs{
			ID:        playlist.ID.String(),
			Name:      playlist.Name,
			Owner:     user.Username,
			Public:    playlist.Public,
			Created:   playlist.CreatedAt.Time,
			Changed:   playlist.UpdatedAt.Time,
			SongCount: len(tracks),
			Duration:  duration,
			Entry:     songs,
		},
	})

}

func (h *Handler) UpdatePlaylistHandler(w http.ResponseWriter, r *http.Request) {
	playlistIdParam, ok := requiredParam(w, r, "playlistId")
	if !ok {
		return
	}

	playlistId, err := parseUUID(playlistIdParam)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "invalid id")
		return
	}

	playlist, err := h.Queries.GetPlaylist(r.Context(), playlistId)
	if err != nil {
		writeError(w, r, rest.CodeDataNotFound, "playlist not found")
		return
	}

	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	if playlist.OwnerID != user.ID {
		writeError(w, r, rest.CodeNotAuthorized, "playlist is not owned by the user")
		return
	}

	nameParam := param(r, "name")
	publicParam := param(r, "public")

	indicesToRemove := params(r, "songIndexToRemove")
	removeIndexes := make([]int32, 0, len(indicesToRemove))
	for _, idxStr := range indicesToRemove {
		idx, err := strconv.ParseInt(idxStr, 10, 32)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid songIndexToRemove")
			return
		}
		removeIndexes = append(removeIndexes, int32(idx))
	}

	songIdsToAdd := params(r, "songIdToAdd")
	addTrackIDs := make([]pgtype.UUID, 0, len(songIdsToAdd))
	for _, sid := range songIdsToAdd {
		trackId, err := parseUUID(sid)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid songIdToAdd")
			return
		}
		addTrackIDs = append(addTrackIDs, trackId)
	}

	if _, err := h.Queries.UpdatePlaylist(r.Context(), sqlc.UpdatePlaylistParams{
		ID:            playlistId,
		Name:          pgtype.Text{String: nameParam, Valid: nameParam != ""},
		Public:        pgtype.Bool{Bool: publicParam == "true", Valid: publicParam != ""},
		RemoveIndexes: removeIndexes,
		AddTrackIds:   addTrackIDs,
	}); err != nil {
		if isForeignKeyViolation(err) {
			writeError(w, r, rest.CodeDataNotFound, "song not found")
			return
		}
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	encodeResponse(w, r, newBaseResponse())
}
