package streaming

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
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
	// ImportMissing, when set, may bring a track that is not in the library
	// yet. It blocks until the track is ready to be served.
	ImportMissing func(*http.Request, pgtype.UUID) (sqlc.Track, error)
}

func (h *Handler) track(r *http.Request, id pgtype.UUID) (sqlc.Track, error) {
	track, err := h.Queries.GetTrack(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) && h.ImportMissing != nil {
		return h.ImportMissing(r, id)
	}
	return track, err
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

	track, err := h.track(r, trackID)
	if err != nil {
		rest.WriteError(w, r, rest.CodeDataNotFound, "track not found")
		return
	}

	if h.OnStreamStart != nil {
		h.OnStreamStart(r, track)
	}

	requestedFormat := rest.Param(r, "format")
	maxBitRate := parseMaxBitRate(rest.Param(r, "maxBitRate"))
	needsTranscode, format := shouldTranscode(track, requestedFormat, maxBitRate)

	sourcePath := track.Path
	_, contentType := TrackSuffixAndContentType(track.Format, track.Path)

	if needsTranscode {
		cacheKey := track.ID.String()
		if info, err := os.Stat(track.Path); err == nil {
			cacheKey = fmt.Sprintf("%s-%d-%d", track.ID.String(), info.ModTime().UnixNano(), info.Size())
		}
		cachePath := CachePath(h.TranscodeCacheDir, cacheKey, format)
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

func parseMaxBitRate(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// sourceBitrateBps returns the track's bitrate in bits per second.
// tracks.bit_rate stores raw ffprobe format.bit_rate (bps), while the
// OpenSubsonic maxBitRate parameter is in kbps.
func sourceBitrateBps(track sqlc.Track) int64 {
	if track.BitRate > 0 {
		return int64(track.BitRate)
	}
	if track.SizeBytes > 0 && track.DurationSeconds > 0 {
		return track.SizeBytes * 8 / int64(track.DurationSeconds)
	}
	return 0
}

func isPassthroughCodec(format string) bool {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "ac3", "eac3", "ec3":
		return true
	default:
		return false
	}
}

func shouldTranscode(track sqlc.Track, requestedFormat string, maxBitRate int) (bool, TranscodeFormat) {
	// format=raw (OpenSubsonic 1.9.0+) explicitly disables transcoding.
	if strings.EqualFold(strings.TrimSpace(requestedFormat), "raw") {
		return false, TranscodeFormat{}
	}
	// AC-3/E-AC-3 can carry Dolby Atmos (JOC) object metadata that ffmpeg
	// discards on re-encode, so only transcode when maxBitRate forces it.
	if (isPassthroughCodec(track.Format) || track.SampleRate <= 48000) && !exceedsMaxBitRate(track, maxBitRate) {
		return false, TranscodeFormat{}
	}
	return true, ResolveFormat(requestedFormat).withChannels(int(track.Channels)).withMaxBitRate(maxBitRate)
}

// exceedsMaxBitRate compares the source with the client's limit, not with the
// target format's default bitrate: a 160 kbps file is fine under a 256 kbps
// limit even though Opus would be encoded at 128. The limit is floored like
// the encoder's, so a source below the floor is never re-encoded upwards.
func exceedsMaxBitRate(track sqlc.Track, maxBitRate int) bool {
	if maxBitRate <= 0 {
		return false
	}
	source := sourceBitrateBps(track)
	// Unknown bitrate: the original can't be proven to meet the limit.
	if source == 0 {
		return true
	}
	// Whole kbps, the parameter's own precision, because container
	// overhead makes a 128 kbps CBR file probe as e.g. 128216 bps.
	return source/1000 > int64(max(maxBitRate, minTranscodeBitrateKbps))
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

	track, err := h.track(r, trackID)
	if err != nil {
		rest.WriteError(w, r, rest.CodeDataNotFound, "track not found")
		return
	}

	_, contentType := TrackSuffixAndContentType(track.Format, track.Path)
	h.serveFile(w, r, track.Path, contentType)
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
