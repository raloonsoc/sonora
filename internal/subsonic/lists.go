package subsonic

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type randomSongsSubsonicResponse struct {
	baseResponse
	RandomSongs songListElement `json:"randomSongs" xml:"randomSongs"`
}

type songsByGenreSubsonicResponse struct {
	baseResponse
	SongsByGenre songListElement `json:"songsByGenre" xml:"songsByGenre"`
}

type songListElement struct {
	Song []songEntry `json:"song,omitempty" xml:"song"`
}

func (h *Handler) GetRandomSongsHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	size := boundedSize(r, "size", 10, 500)

	params := sqlc.ListRandomTracksParams{Limit: int32(size)}
	if genre := param(r, "genre"); genre != "" {
		params.Genre = pgtype.Text{String: genre, Valid: true}
	}
	if year := intParam(r, "fromYear", 0); year > 0 {
		params.FromYear = pgtype.Int4{Int32: int32(year), Valid: true}
	}
	if year := intParam(r, "toYear", 0); year > 0 {
		params.ToYear = pgtype.Int4{Int32: int32(year), Valid: true}
	}

	tracks, err := h.Queries.ListRandomTracks(r.Context(), params)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	songs, err := h.songEntries(r.Context(), user.ID, tracks)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, randomSongsSubsonicResponse{
		baseResponse: newBaseResponse(),
		RandomSongs:  songListElement{Song: songs},
	})
}

func (h *Handler) GetSongsByGenreHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	genre, ok := requiredParam(w, r, "genre")
	if !ok {
		return
	}

	count := boundedSize(r, "count", 10, 500)
	offset := intParam(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}

	tracks, err := h.Queries.ListTracksByGenre(r.Context(), sqlc.ListTracksByGenreParams{
		Genre:  genre,
		Limit:  int32(count),
		Offset: int32(offset),
	})
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	songs, err := h.songEntries(r.Context(), user.ID, tracks)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, songsByGenreSubsonicResponse{
		baseResponse: newBaseResponse(),
		SongsByGenre: songListElement{Song: songs},
	})
}
