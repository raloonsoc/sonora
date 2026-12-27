package subsonic

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type sharesSubsonicResponse struct {
	baseResponse
	Shares sharesElement `json:"shares" xml:"shares"`
}

type sharesElement struct {
	Share []shareEntry `json:"share,omitempty" xml:"share"`
}

type shareEntry struct {
	ID          string      `json:"id" xml:"id,attr"`
	URL         string      `json:"url" xml:"url,attr"`
	Description string      `json:"description,omitempty" xml:"description,attr,omitempty"`
	Username    string      `json:"username" xml:"username,attr"`
	Created     time.Time   `json:"created" xml:"created,attr"`
	Expires     *time.Time  `json:"expires,omitempty" xml:"expires,attr,omitempty"`
	LastVisited *time.Time  `json:"lastVisited,omitempty" xml:"lastVisited,attr,omitempty"`
	VisitCount  int         `json:"visitCount" xml:"visitCount,attr"`
	Entry       []songEntry `json:"entry,omitempty" xml:"entry"`
}

// baseURL returns the externally visible origin, preferring the configured
// public URL and otherwise honouring reverse-proxy forwarding headers.
func (h *Handler) baseURL(r *http.Request) string {
	if h.PublicURL != "" {
		return strings.TrimRight(h.PublicURL, "/")
	}

	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if forwarded := r.Header.Get("X-Forwarded-Proto"); forwarded != "" {
		scheme = firstForwardedValue(forwarded)
	}
	host := r.Host
	if forwarded := r.Header.Get("X-Forwarded-Host"); forwarded != "" {
		host = firstForwardedValue(forwarded)
	}
	return scheme + "://" + host
}

func firstForwardedValue(value string) string {
	return strings.TrimSpace(strings.Split(value, ",")[0])
}

func (h *Handler) shareURL(r *http.Request, id string) string {
	return h.baseURL(r) + "/share/" + id
}

func (h *Handler) GetSharesHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	entries := make([]shareEntry, 0)
	if user.IsAdmin {
		rows, err := h.Queries.ListAllShares(r.Context())
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
		for _, row := range rows {
			entry, err := h.buildShareEntry(r.Context(), user.ID, row.ID, row.Description, row.Username, row.CreatedAt, row.ExpiresAt, row.LastVisitedAt, row.VisitCount)
			if err != nil {
				writeError(w, r, rest.CodeGeneric, "internal error")
				return
			}
			entry.URL = h.shareURL(r, entry.ID)
			entries = append(entries, entry)
		}
	} else {
		rows, err := h.Queries.ListSharesByOwner(r.Context(), user.ID)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
		for _, row := range rows {
			entry, err := h.buildShareEntry(r.Context(), user.ID, row.ID, row.Description, row.Username, row.CreatedAt, row.ExpiresAt, row.LastVisitedAt, row.VisitCount)
			if err != nil {
				writeError(w, r, rest.CodeGeneric, "internal error")
				return
			}
			entry.URL = h.shareURL(r, entry.ID)
			entries = append(entries, entry)
		}
	}

	encodeResponse(w, r, sharesSubsonicResponse{
		baseResponse: newBaseResponse(),
		Shares:       sharesElement{Share: entries},
	})
}

func (h *Handler) buildShareEntry(ctx context.Context, userID, id pgtype.UUID, description, username string, created pgtype.Timestamptz, expires, lastVisited pgtype.Timestamptz, visitCount int32) (shareEntry, error) {
	tracks, err := h.Queries.ListShareTracks(ctx, id)
	if err != nil {
		return shareEntry{}, err
	}
	songs, err := h.songEntries(ctx, userID, tracks)
	if err != nil {
		return shareEntry{}, err
	}

	entry := shareEntry{
		ID:          id.String(),
		Description: description,
		Username:    username,
		Created:     created.Time,
		VisitCount:  int(visitCount),
		Entry:       songs,
	}
	if expires.Valid {
		entry.Expires = &expires.Time
	}
	if lastVisited.Valid {
		entry.LastVisited = &lastVisited.Time
	}
	return entry, nil
}

func (h *Handler) CreateShareHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	ids := params(r, "id")
	if len(ids) == 0 {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: id")
		return
	}

	expiresAt, ok := shareExpires(w, r)
	if !ok {
		return
	}

	type resolvedEntry struct {
		itemType string
		itemID   pgtype.UUID
	}
	resolved := make([]resolvedEntry, 0, len(ids))
	for _, idParam := range ids {
		id, err := parseUUID(idParam)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid id")
			return
		}

		if _, err := h.Queries.GetTrack(r.Context(), id); err == nil {
			resolved = append(resolved, resolvedEntry{itemType: "track", itemID: id})
			continue
		} else if !errors.Is(err, pgx.ErrNoRows) {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		if _, err := h.Queries.GetAlbum(r.Context(), id); err == nil {
			resolved = append(resolved, resolvedEntry{itemType: "album", itemID: id})
			continue
		} else if !errors.Is(err, pgx.ErrNoRows) {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		if _, err := h.Queries.GetPlaylist(r.Context(), id); err == nil {
			resolved = append(resolved, resolvedEntry{itemType: "playlist", itemID: id})
			continue
		} else if !errors.Is(err, pgx.ErrNoRows) {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		writeError(w, r, rest.CodeDataNotFound, "share entry not found")
		return
	}

	share, err := h.Queries.CreateShare(r.Context(), sqlc.CreateShareParams{
		UserID:      user.ID,
		Description: param(r, "description"),
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	for i, entry := range resolved {
		if err := h.Queries.AddShareEntry(r.Context(), sqlc.AddShareEntryParams{
			ShareID:  share.ID,
			Position: int32(i),
			ItemType: entry.itemType,
			ItemID:   entry.itemID,
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
	}

	entry, err := h.buildShareEntry(r.Context(), user.ID, share.ID, share.Description, user.Username, share.CreatedAt, share.ExpiresAt, share.LastVisitedAt, share.VisitCount)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	entry.URL = h.shareURL(r, entry.ID)

	encodeResponse(w, r, sharesSubsonicResponse{
		baseResponse: newBaseResponse(),
		Shares:       sharesElement{Share: []shareEntry{entry}},
	})
}

func (h *Handler) UpdateShareHandler(w http.ResponseWriter, r *http.Request) {
	share, ok := h.authorizedShare(w, r)
	if !ok {
		return
	}

	description := share.Description
	if paramPresent(r, "description") {
		description = param(r, "description")
	}

	expiresAt := share.ExpiresAt
	if paramPresent(r, "expires") {
		parsed, ok := shareExpires(w, r)
		if !ok {
			return
		}
		expiresAt = parsed
	}

	if _, err := h.Queries.UpdateShare(r.Context(), sqlc.UpdateShareParams{
		ID:          share.ID,
		Description: description,
		ExpiresAt:   expiresAt,
	}); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) DeleteShareHandler(w http.ResponseWriter, r *http.Request) {
	share, ok := h.authorizedShare(w, r)
	if !ok {
		return
	}

	if _, err := h.Queries.DeleteShare(r.Context(), share.ID); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

// authorizedShare loads the share named by the id parameter and checks that
// the current user may modify it. Missing and malformed ids are reported in
// the same way as other handlers; the ownership check follows the spec's
// "owner or administrator" rule.
func (h *Handler) authorizedShare(w http.ResponseWriter, r *http.Request) (sqlc.Share, bool) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return sqlc.Share{}, false
	}

	share, err := h.Queries.GetShare(r.Context(), id)
	if err != nil {
		writeError(w, r, rest.CodeDataNotFound, "share not found")
		return sqlc.Share{}, false
	}

	user, ok := currentUser(w, r)
	if !ok {
		return sqlc.Share{}, false
	}
	if share.UserID != user.ID && !user.IsAdmin {
		writeError(w, r, rest.CodeNotAuthorized, "share is not owned by the user")
		return sqlc.Share{}, false
	}

	return share, true
}

// shareExpires parses the expires parameter (milliseconds since the epoch).
// A zero or absent value means the share never expires.
func shareExpires(w http.ResponseWriter, r *http.Request) (pgtype.Timestamptz, bool) {
	value := param(r, "expires")
	if value == "" {
		return pgtype.Timestamptz{}, true
	}
	milliseconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil || milliseconds < 0 {
		writeError(w, r, rest.CodeGeneric, "invalid expires")
		return pgtype.Timestamptz{}, false
	}
	if milliseconds == 0 {
		return pgtype.Timestamptz{}, true
	}
	return pgtype.Timestamptz{Time: time.UnixMilli(milliseconds), Valid: true}, true
}

// paramPresent distinguishes an absent parameter from one sent with an empty
// value, which updateShare needs to allow clearing fields.
func paramPresent(r *http.Request, key string) bool {
	_ = r.ParseForm()
	_, ok := r.Form[key]
	return ok
}
