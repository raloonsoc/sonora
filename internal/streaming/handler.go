package streaming

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type Handler struct {
	Queries           *sqlc.Queries
	TranscodeCacheDir string
	TranscodeSem      chan struct{}
	// OnStreamStart, when set, runs after a stream request resolves its
	// track. The Subsonic router uses it to record now-playing state without
	// this package importing subsonic.
	OnStreamStart func(*http.Request, sqlc.Track)
}

func (h *Handler) StreamHandler(w http.ResponseWriter, r *http.Request) {
	idParam := rest.Param(r, "id")
	if idParam == "" {
		rest.WriteError(w, r, rest.CodeMissingParameter, "required parameter is missing: id")
		return
	}

	var trackID pgtype.UUID
	if err := trackID.Scan(idParam); err != nil {
		rest.WriteError(w, r, rest.CodeGeneric, "invalid id")
		return
	}

	track, err := h.Queries.GetTrack(r.Context(), trackID)
	if err != nil {
		rest.WriteError(w, r, rest.CodeDataNotFound, "track not found")
		return
	}

	if h.OnStreamStart != nil {
		h.OnStreamStart(r, track)
	}

	// format=raw (OpenSubsonic 1.9.0+) explicitly disables transcoding,
	// same as when the source is already within the passthrough range.
	requestedFormat := rest.Param(r, "format")
	raw := strings.EqualFold(strings.TrimSpace(requestedFormat), "raw")
	needsTranscode := track.SampleRate > 48000 && !raw

	sourcePath := track.Path
	contentType := ContentTypeForFormat(track.Format)

	if needsTranscode {
		format := ResolveFormat(requestedFormat)
		cachePath := CachePath(h.TranscodeCacheDir, track.ID.String(), format)
		if err := h.ensureTranscoded(r.Context(), track.Path, cachePath, format); err != nil {
			if r.Context().Err() == nil {
				rest.WriteError(w, r, rest.CodeGeneric, "transcode failed")
			}
			return
		}
		sourcePath = cachePath
		contentType = format.ContentType
	}

	h.serveFile(w, r, sourcePath, contentType)
}

// DownloadHandler serves the original file with the same Range support as
// stream, but never transcodes.
func (h *Handler) DownloadHandler(w http.ResponseWriter, r *http.Request) {
	idParam := rest.Param(r, "id")
	if idParam == "" {
		rest.WriteError(w, r, rest.CodeMissingParameter, "required parameter is missing: id")
		return
	}

	var trackID pgtype.UUID
	if err := trackID.Scan(idParam); err != nil {
		rest.WriteError(w, r, rest.CodeGeneric, "invalid id")
		return
	}

	track, err := h.Queries.GetTrack(r.Context(), trackID)
	if err != nil {
		rest.WriteError(w, r, rest.CodeDataNotFound, "track not found")
		return
	}

	h.serveFile(w, r, track.Path, ContentTypeForFormat(track.Format))
}

func (h *Handler) serveFile(w http.ResponseWriter, r *http.Request, sourcePath, contentType string) {
	file, err := os.Open(sourcePath)
	if errors.Is(err, os.ErrNotExist) {
		rest.WriteError(w, r, rest.CodeDataNotFound, "file not found")
		return
	}
	if err != nil {
		rest.WriteError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		rest.WriteError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}

	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func (h *Handler) ensureTranscoded(ctx context.Context, sourcePath, cachePath string, format TranscodeFormat) error {
	if CacheExists(cachePath) {
		return nil
	}

	// Waiters queue on the path lock without holding a transcode slot, so a
	// burst of requests for one track can't starve transcodes of other tracks.
	unlock := lockForPath(cachePath)
	defer unlock()

	// Another request may have produced the file while this one waited for
	// the path lock.
	if CacheExists(cachePath) {
		return nil
	}

	release, ok := h.acquireTranscodeSlot(ctx)
	if !ok {
		return ctx.Err()
	}
	defer release()

	return Transcode(ctx, sourcePath, cachePath, format)
}

func (h *Handler) acquireTranscodeSlot(ctx context.Context) (func(), bool) {
	if h.TranscodeSem == nil {
		return func() {}, true
	}
	select {
	case h.TranscodeSem <- struct{}{}:
		return func() { <-h.TranscodeSem }, true
	case <-ctx.Done():
		return nil, false
	}
}
