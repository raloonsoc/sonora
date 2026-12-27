package subsonic

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type bookmarksSubsonicResponse struct {
	baseResponse
	Bookmarks bookmarksElement `json:"bookmarks" xml:"bookmarks"`
}

type bookmarksElement struct {
	Bookmark []bookmarkEntry `json:"bookmark,omitempty" xml:"bookmark"`
}

type bookmarkEntry struct {
	Entry    bookmarkSongEntry `json:"entry" xml:"entry"`
	Position int64             `json:"position" xml:"position,attr"`
	Username string            `json:"username" xml:"username,attr"`
	Comment  string            `json:"comment,omitempty" xml:"comment,attr,omitempty"`
	Created  time.Time         `json:"created" xml:"created,attr"`
	Changed  time.Time         `json:"changed" xml:"changed,attr"`
}

// bookmarkSongEntry is a song entry with the bookmark position attached, as
// the bookmarks endpoint requires.
type bookmarkSongEntry struct {
	songEntry
	BookmarkPosition *int64 `json:"bookmarkPosition,omitempty" xml:"bookmarkPosition,attr,omitempty"`
}

func (h *Handler) GetBookmarksHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	bookmarks, err := h.Queries.ListBookmarksByUser(r.Context(), user.ID)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	ids := make([]pgtype.UUID, 0, len(bookmarks))
	for _, bookmark := range bookmarks {
		ids = append(ids, bookmark.TrackID)
	}
	tracks, err := h.tracksByIDs(r.Context(), ids)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	songs, err := h.songEntries(r.Context(), user.ID, tracks)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	songByID := make(map[string]songEntry, len(songs))
	for _, song := range songs {
		songByID[song.ID] = song
	}

	entries := make([]bookmarkEntry, 0, len(bookmarks))
	for _, bookmark := range bookmarks {
		song, ok := songByID[bookmark.TrackID.String()]
		if !ok {
			continue
		}
		position := bookmark.PositionMs
		entries = append(entries, bookmarkEntry{
			Entry:    bookmarkSongEntry{songEntry: song, BookmarkPosition: &position},
			Position: bookmark.PositionMs,
			Username: user.Username,
			Comment:  bookmark.Comment,
			Created:  bookmark.CreatedAt.Time,
			Changed:  bookmark.UpdatedAt.Time,
		})
	}

	encodeResponse(w, r, bookmarksSubsonicResponse{
		baseResponse: newBaseResponse(),
		Bookmarks:    bookmarksElement{Bookmark: entries},
	})
}

func (h *Handler) CreateBookmarkHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	trackID, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	rawPosition, ok := requiredParam(w, r, "position")
	if !ok {
		return
	}
	position, err := parseMilliseconds(rawPosition)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "invalid position")
		return
	}
	if _, err := h.Queries.GetTrack(r.Context(), trackID); err != nil {
		writeError(w, r, rest.CodeDataNotFound, "song not found")
		return
	}

	if _, err := h.Queries.UpsertBookmark(r.Context(), sqlc.UpsertBookmarkParams{
		UserID:     user.ID,
		TrackID:    trackID,
		PositionMs: position,
		Comment:    param(r, "comment"),
	}); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) DeleteBookmarkHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	trackID, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	if err := h.Queries.DeleteBookmark(r.Context(), sqlc.DeleteBookmarkParams{
		UserID:  user.ID,
		TrackID: trackID,
	}); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

func parseMilliseconds(value string) (int64, error) {
	if value == "" {
		return 0, nil
	}
	ms, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, err
	}
	if ms < 0 {
		return 0, errors.New("negative position")
	}
	return ms, nil
}
