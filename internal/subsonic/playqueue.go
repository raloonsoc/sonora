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

type playQueueSubsonicResponse struct {
	baseResponse
	PlayQueue playQueueEntry `json:"playQueue" xml:"playQueue"`
}

type playQueueEntry struct {
	Current   string      `json:"current,omitempty" xml:"current,attr,omitempty"`
	Position  int64       `json:"position" xml:"position,attr"`
	Username  string      `json:"username" xml:"username,attr"`
	Changed   time.Time   `json:"changed" xml:"changed,attr"`
	ChangedBy string      `json:"changedBy" xml:"changedBy,attr"`
	Entry     []songEntry `json:"entry,omitempty" xml:"entry"`
}

type playQueueByIndexSubsonicResponse struct {
	baseResponse
	PlayQueueByIndex playQueueByIndexEntry `json:"playQueueByIndex" xml:"playQueueByIndex"`
}

type playQueueByIndexEntry struct {
	CurrentIndex *int        `json:"currentIndex,omitempty" xml:"currentIndex,attr,omitempty"`
	Position     int64       `json:"position" xml:"position,attr"`
	Username     string      `json:"username" xml:"username,attr"`
	Changed      time.Time   `json:"changed" xml:"changed,attr"`
	ChangedBy    string      `json:"changedBy" xml:"changedBy,attr"`
	Entry        []songEntry `json:"entry,omitempty" xml:"entry"`
}

func (h *Handler) GetPlayQueueHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	queue, entries, found, err := h.playQueue(r, user)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	response := playQueueEntry{
		Position:  queue.PositionMs,
		Username:  user.Username,
		Changed:   changedTime(queue, found),
		ChangedBy: queue.ChangedBy,
		Entry:     entries,
	}
	if queue.CurrentTrackID.Valid {
		response.Current = queue.CurrentTrackID.String()
	}

	encodeResponse(w, r, playQueueSubsonicResponse{
		baseResponse: newBaseResponse(),
		PlayQueue:    response,
	})
}

func (h *Handler) SavePlayQueueHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	trackIDs, ok := paramTrackIDs(w, r)
	if !ok {
		return
	}
	if len(trackIDs) == 0 {
		if err := h.Queries.DeletePlayQueue(r.Context(), user.ID); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
		encodeResponse(w, r, newBaseResponse())
		return
	}

	current := param(r, "current")
	if current == "" && len(trackIDs) > 0 {
		current = trackIDs[0].String()
	}
	currentIndex, found := indexOf(trackIDs, current)
	if !found {
		currentIndex = 0
	}
	position, err := parseMilliseconds(param(r, "position"))
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "invalid position")
		return
	}

	if !h.replacePlayQueue(w, r, user, trackIDs, currentIndex, position) {
		return
	}
	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) GetPlayQueueByIndexHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	queue, entries, found, err := h.playQueue(r, user)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	response := playQueueByIndexEntry{
		Position:  queue.PositionMs,
		Username:  user.Username,
		Changed:   changedTime(queue, found),
		ChangedBy: queue.ChangedBy,
		Entry:     entries,
	}
	if found {
		index := int(queue.CurrentIndex)
		response.CurrentIndex = &index
	}

	encodeResponse(w, r, playQueueByIndexSubsonicResponse{
		baseResponse:     newBaseResponse(),
		PlayQueueByIndex: response,
	})
}

func (h *Handler) SavePlayQueueByIndexHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	trackIDs, ok := paramTrackIDs(w, r)
	if !ok {
		return
	}
	if len(trackIDs) == 0 {
		if err := h.Queries.DeletePlayQueue(r.Context(), user.ID); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
		encodeResponse(w, r, newBaseResponse())
		return
	}

	rawIndex := param(r, "currentIndex")
	if rawIndex == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: currentIndex")
		return
	}
	currentIndex, err := strconv.Atoi(rawIndex)
	if err != nil || currentIndex < 0 || currentIndex >= len(trackIDs) {
		writeError(w, r, rest.CodeMissingParameter, "currentIndex is out of range")
		return
	}
	position, err := parseMilliseconds(param(r, "position"))
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "invalid position")
		return
	}

	if !h.replacePlayQueue(w, r, user, trackIDs, currentIndex, position) {
		return
	}
	encodeResponse(w, r, newBaseResponse())
}

// playQueue loads the saved queue for a user. found is false when no queue has
// been saved yet, in which case the zero row produces an empty response.
func (h *Handler) playQueue(r *http.Request, user sqlc.User) (sqlc.PlayQueue, []songEntry, bool, error) {
	queue, err := h.Queries.GetPlayQueue(r.Context(), user.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return sqlc.PlayQueue{}, []songEntry{}, false, nil
	}
	if err != nil {
		return sqlc.PlayQueue{}, nil, false, err
	}

	trackIDs, err := h.Queries.ListPlayQueueTracks(r.Context(), user.ID)
	if err != nil {
		return sqlc.PlayQueue{}, nil, false, err
	}
	tracks, err := h.tracksByIDs(r.Context(), trackIDs)
	if err != nil {
		return sqlc.PlayQueue{}, nil, false, err
	}
	entries, err := h.songEntries(r.Context(), user.ID, tracks)
	if err != nil {
		return sqlc.PlayQueue{}, nil, false, err
	}
	return queue, entries, true, nil
}

func (h *Handler) replacePlayQueue(w http.ResponseWriter, r *http.Request, user sqlc.User, trackIDs []pgtype.UUID, currentIndex int, position int64) bool {
	var currentTrackID pgtype.UUID
	if currentIndex >= 0 && currentIndex < len(trackIDs) {
		currentTrackID = trackIDs[currentIndex]
	}

	if err := h.Queries.UpsertPlayQueue(r.Context(), sqlc.UpsertPlayQueueParams{
		UserID:         user.ID,
		CurrentTrackID: currentTrackID,
		CurrentIndex:   int32(currentIndex),
		PositionMs:     position,
		ChangedBy:      param(r, "c"),
	}); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return false
	}

	if err := h.Queries.DeletePlayQueueTracks(r.Context(), user.ID); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return false
	}
	for position, trackID := range trackIDs {
		if err := h.Queries.InsertPlayQueueTrack(r.Context(), sqlc.InsertPlayQueueTrackParams{
			UserID:   user.ID,
			Position: int32(position),
			TrackID:  trackID,
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return false
		}
	}
	return true
}

func paramTrackIDs(w http.ResponseWriter, r *http.Request) ([]pgtype.UUID, bool) {
	return uuidParams(w, r, "id")
}

func indexOf(ids []pgtype.UUID, raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	for i, id := range ids {
		if id.String() == raw {
			return i, true
		}
	}
	return 0, false
}

func changedTime(queue sqlc.PlayQueue, found bool) time.Time {
	if !found {
		return time.Time{}
	}
	return queue.UpdatedAt.Time
}
