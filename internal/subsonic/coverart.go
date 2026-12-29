package subsonic

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/rest"
)

func (h *Handler) GetCoverArtHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	h.serveCoverArt(w, r, id)
}

// ImageHandler serves artwork through a signed, unauthenticated URL so that
// external metadata clients can load it without Subsonic credentials.
func (h *Handler) ImageHandler(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUID(r.PathValue("id"))
	if err != nil || !h.validImageSignature(id.String(), r.URL.Query().Get("sig")) {
		http.NotFound(w, r)
		return
	}
	h.serveCoverArt(w, r, id)
}

func (h *Handler) imageSignature(id string) string {
	mac := hmac.New(sha256.New, []byte(h.SecretKey))
	_, _ = mac.Write([]byte("img:" + id))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

func (h *Handler) validImageSignature(id, signature string) bool {
	return signature != "" && hmac.Equal([]byte(signature), []byte(h.imageSignature(id)))
}

func (h *Handler) imageURL(r *http.Request, id pgtype.UUID) string {
	return h.baseURL(r) + "/img/" + id.String() + "?sig=" + h.imageSignature(id.String())
}

func (h *Handler) serveCoverArt(w http.ResponseWriter, r *http.Request, entityID pgtype.UUID) {
	album, err := h.Queries.GetAlbum(r.Context(), entityID)
	if errors.Is(err, pgx.ErrNoRows) {
		h.serveArtistImage(w, r, entityID)
		return
	}
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	if album.CoverArtPath == "" {
		writeError(w, r, rest.CodeDataNotFound, "cover art not found")
		return
	}

	file, err := os.Open(album.CoverArtPath)
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, r, rest.CodeDataNotFound, "cover art not found")
		return
	}
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

// serveArtistImage handles the ids that aren't albums. Artist photos are a
// remote URL (Deezer), so they're served via redirect rather than os.Open.
func (h *Handler) serveArtistImage(w http.ResponseWriter, r *http.Request, artistID pgtype.UUID) {
	artist, err := h.Queries.GetArtist(r.Context(), artistID)
	if errors.Is(err, pgx.ErrNoRows) {
		h.serveExternalSongCover(w, r, artistID)
		return
	}
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	if artist.ImageUrl == "" {
		writeError(w, r, rest.CodeDataNotFound, "cover art not found")
		return
	}
	http.Redirect(w, r, artist.ImageUrl, http.StatusFound)
}

func (h *Handler) serveExternalSongCover(w http.ResponseWriter, r *http.Request, songID pgtype.UUID) {
	user, ok := userFromContext(r)
	if !ok || !h.canImport(user) {
		writeError(w, r, rest.CodeDataNotFound, "cover art not found")
		return
	}
	song, err := h.Importer.Song(r.Context(), songID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && song.CoverUrl == "") {
		writeError(w, r, rest.CodeDataNotFound, "cover art not found")
		return
	}
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	http.Redirect(w, r, song.CoverUrl, http.StatusFound)
}
