package subsonic

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type playlistsSubsonicResponse struct {
	baseResponse
	Playlists playlistsEntry `json:"playlists" xml:"playlists"`
}

type playlistsEntry struct {
	Playlist []playlistItem `json:"playlist" xml:"playlist"`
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
	Entry     []songEntry `json:"entry" xml:"entry"`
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

	var playlist sqlc.Playlist
	var err error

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
		if err := h.Queries.ClearPlaylistTracks(r.Context(), playlist.ID); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
	}

	trackIDs := make([]pgtype.UUID, 0, len(songIds))
	for i, sid := range songIds {
		trackId, err := parseUUID(sid)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid songId")
			return
		}
		trackIDs = append(trackIDs, trackId)
		if _, err := h.Queries.AddPlaylistTrack(r.Context(), sqlc.AddPlaylistTrackParams{
			PlaylistID: playlist.ID,
			TrackID:    trackId,
			Position:   int32(i),
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
	}

	tracks, err := h.tracksByIDs(r.Context(), trackIDs)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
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

	effectiveName := playlist.Name
	if nameParam != "" {
		effectiveName = nameParam
	}
	effectivePublic := playlist.Public
	if publicParam != "" {
		effectivePublic = publicParam == "true"
	}

	playlist, err = h.Queries.UpdatePlaylist(r.Context(), sqlc.UpdatePlaylistParams{
		ID:     playlistId,
		Name:   effectiveName,
		Public: effectivePublic,
	})
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	indicesToRemove := params(r, "songIndexToRemove")
	positions := make([]int, 0, len(indicesToRemove))
	for _, idxStr := range indicesToRemove {
		pos, err := strconv.Atoi(idxStr)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid songIndexToRemove")
			return
		}
		positions = append(positions, pos)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(positions)))

	for _, pos := range positions {
		if err := h.Queries.RemovePlaylistTrackAtPosition(r.Context(), sqlc.RemovePlaylistTrackAtPositionParams{
			PlaylistID: playlistId,
			Position:   int32(pos),
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
		if err := h.Queries.ShiftPlaylistTracksAfterPosition(r.Context(), sqlc.ShiftPlaylistTracksAfterPositionParams{
			PlaylistID: playlistId,
			Position:   int32(pos),
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
	}

	songIdsToAdd := params(r, "songIdToAdd")
	count, err := h.Queries.CountPlaylistTracks(r.Context(), playlistId)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	for i, sid := range songIdsToAdd {
		trackId, err := parseUUID(sid)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid songIdToAdd")
			return
		}
		if _, err := h.Queries.AddPlaylistTrack(r.Context(), sqlc.AddPlaylistTrackParams{
			PlaylistID: playlistId,
			TrackID:    trackId,
			Position:   int32(count) + int32(i),
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
	}
	encodeResponse(w, r, newBaseResponse())
}
