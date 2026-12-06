// Package share serves the unauthenticated pages behind a share link and
// streams the tracks it contains. A share link is deliberately readable
// without a Sonora account.
package share

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/streaming"
)

type Handler struct {
	Queries *sqlc.Queries
	Streams *streaming.Handler
}

// Register mounts the public share routes on mux. They intentionally live
// outside /rest so no Subsonic authentication is applied.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /share/{id}", h.PageHandler)
	mux.HandleFunc("GET /share/{id}/stream/{trackId}", h.StreamHandler)
}

type pageTrack struct {
	ID       string
	Title    string
	Artist   string
	Album    string
	Duration string
}

type pageData struct {
	ShareID     string
	Description string
	Tracks      []pageTrack
}

var pageTemplate = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{if .Description}}{{.Description}} · {{end}}Shared music</title>
<style>
  :root { color-scheme: light dark; }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    padding: 2rem 1rem 4rem;
    font-family: system-ui, -apple-system, "Segoe UI", sans-serif;
    line-height: 1.5;
    background: #f6f5f2;
    color: #1d1c1a;
  }
  main { max-width: 46rem; margin: 0 auto; }
  h1 { font-size: 1.5rem; margin: 0 0 .25rem; }
  .description { margin: 0 0 2rem; color: #5c5a55; }
  .share { display: grid; gap: 1rem; }
  .track {
    padding: 1rem;
    border: 1px solid #dedbd4;
    border-radius: .75rem;
    background: #fff;
  }
  .meta { margin: 0 0 .75rem; }
  .title { font-weight: 600; }
  .detail { color: #5c5a55; font-size: .9rem; }
  audio { width: 100%; }
  .empty { color: #5c5a55; }
  @media (prefers-color-scheme: dark) {
    body { background: #191817; color: #f2f0ec; }
    .track { background: #232220; border-color: #3a3835; }
    .description, .detail, .empty { color: #a8a49c; }
  }
</style>
</head>
<body>
<main>
  <h1>Shared music</h1>
  {{if .Description}}<p class="description">{{.Description}}</p>{{end}}
  {{if .Tracks}}
  <div class="share">
    {{range .Tracks}}
    <article class="track">
      <p class="meta">
        <span class="title">{{.Title}}</span><br>
        <span class="detail">{{if .Artist}}{{.Artist}}{{end}}{{if .Album}} · {{.Album}}{{end}}{{if .Duration}} · {{.Duration}}{{end}}</span>
      </p>
      <audio controls preload="none" src="/share/{{$.ShareID}}/stream/{{.ID}}"></audio>
    </article>
    {{end}}
  </div>
  {{else}}
  <p class="empty">This share does not contain any playable tracks.</p>
  {{end}}
</main>
</body>
</html>
`))

var notFoundTemplate = template.Must(template.New("notfound").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Share not found</title>
<style>
  :root { color-scheme: light dark; }
  body {
    margin: 0;
    min-height: 100vh;
    display: grid;
    place-items: center;
    padding: 2rem;
    font-family: system-ui, -apple-system, "Segoe UI", sans-serif;
    background: #f6f5f2;
    color: #1d1c1a;
    text-align: center;
  }
  h1 { font-size: 1.5rem; margin: 0 0 .5rem; }
  p { margin: 0; color: #5c5a55; }
  @media (prefers-color-scheme: dark) {
    body { background: #191817; color: #f2f0ec; }
    p { color: #a8a49c; }
  }
</style>
</head>
<body>
<main>
  <h1>Share not found</h1>
  <p>This link is invalid or has expired.</p>
</main>
</body>
</html>
`))

func (h *Handler) PageHandler(w http.ResponseWriter, r *http.Request) {
	shareID, ok := parseUUID(r.PathValue("id"))
	if !ok {
		h.writeNotFound(w)
		return
	}

	share, err := h.Queries.GetActiveShare(r.Context(), shareID)
	if errors.Is(err, pgx.ErrNoRows) {
		h.writeNotFound(w)
		return
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if err := h.Queries.RecordShareVisit(r.Context(), shareID); err != nil {
		slog.Warn("share: recording visit failed", "share_id", share.ID.String(), "error", err)
	}

	tracks, err := h.Queries.ListShareTracks(r.Context(), shareID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	data := pageData{
		ShareID:     share.ID.String(),
		Description: share.Description,
		Tracks:      h.tracks(r, tracks),
	}

	var body bytes.Buffer
	if err := pageTemplate.Execute(&body, data); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = body.WriteTo(w)
}

func (h *Handler) StreamHandler(w http.ResponseWriter, r *http.Request) {
	shareID, ok := parseUUID(r.PathValue("id"))
	if !ok {
		h.writeNotFound(w)
		return
	}
	trackID, ok := parseUUID(r.PathValue("trackId"))
	if !ok {
		h.writeNotFound(w)
		return
	}

	containsTrack, err := h.Queries.ShareContainsTrack(r.Context(), sqlc.ShareContainsTrackParams{
		ID:     shareID,
		ItemID: trackID,
	})
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !containsTrack {
		h.writeNotFound(w)
		return
	}

	// Reuse the regular streaming handler with format=raw so the original
	// file is served without transcoding.
	streamRequest := r.Clone(r.Context())
	streamRequest.URL.RawQuery = url.Values{
		"id":     {trackID.String()},
		"format": {"raw"},
	}.Encode()
	streamRequest.Form = nil
	streamRequest.PostForm = nil
	h.Streams.StreamHandler(w, streamRequest)
}

func (h *Handler) tracks(r *http.Request, tracks []sqlc.Track) []pageTrack {
	result := make([]pageTrack, 0, len(tracks))
	for _, track := range tracks {
		item := pageTrack{
			ID:       track.ID.String(),
			Title:    track.Title,
			Duration: formatDuration(track.DurationSeconds),
		}
		if artist, err := h.Queries.GetArtist(r.Context(), track.ArtistID); err == nil {
			item.Artist = artist.Name
		}
		if album, err := h.Queries.GetAlbum(r.Context(), track.AlbumID); err == nil {
			item.Album = album.Title
		}
		result = append(result, item)
	}
	return result
}

func (h *Handler) writeNotFound(w http.ResponseWriter) {
	var body bytes.Buffer
	if err := notFoundTemplate.Execute(&body, nil); err != nil {
		http.Error(w, "share not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = body.WriteTo(w)
}

func parseUUID(value string) (pgtype.UUID, bool) {
	var id pgtype.UUID
	if err := id.Scan(value); err != nil {
		return pgtype.UUID{}, false
	}
	return id, true
}

func formatDuration(seconds int32) string {
	if seconds <= 0 {
		return ""
	}
	duration := time.Duration(seconds) * time.Second
	if duration >= time.Hour {
		return fmt.Sprintf("%d:%02d:%02d", int(duration.Hours()), int(duration.Minutes())%60, int(duration.Seconds())%60)
	}
	return fmt.Sprintf("%d:%02d", int(duration.Minutes()), int(duration.Seconds())%60)
}
