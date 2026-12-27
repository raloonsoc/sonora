package subsonic

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type albumListSubsonicResponse struct {
	baseResponse
	AlbumList2 albumListEntry `json:"albumList2" xml:"albumList2"`
}

type albumListLegacySubsonicResponse struct {
	baseResponse
	AlbumList albumListLegacyEntry `json:"albumList" xml:"albumList"`
}

type albumListEntry struct {
	Album []albumListItem `json:"album,omitempty" xml:"album"`
}

type albumListLegacyEntry struct {
	Album []legacyChild `json:"album,omitempty" xml:"album"`
}

type albumListItem struct {
	ID         string     `json:"id" xml:"id,attr"`
	Name       string     `json:"name" xml:"name,attr"`
	CoverArt   string     `json:"coverArt" xml:"coverArt,attr"`
	SongCount  int        `json:"songCount" xml:"songCount,attr"`
	Created    time.Time  `json:"created" xml:"created,attr"`
	Duration   int        `json:"duration" xml:"duration,attr"`
	PlayCount  int        `json:"playCount" xml:"playCount,attr"`
	ArtistID   string     `json:"artistId" xml:"artistId,attr"`
	Artist     string     `json:"artist" xml:"artist,attr"`
	Year       int        `json:"year" xml:"year,attr"`
	Genre      string     `json:"genre" xml:"genre,attr"`
	Starred    *time.Time `json:"starred,omitempty" xml:"starred,attr,omitempty"`
	UserRating int        `json:"userRating,omitempty" xml:"userRating,attr,omitempty"`
}

// albumRow matches the column set every album-list query returns, so each
// sqlc row type converts to it directly without repeating the mapping.
type albumRow struct {
	ID              pgtype.UUID
	Title           string
	ArtistID        pgtype.UUID
	ReleaseYear     pgtype.Int4
	CoverArtPath    string
	CreatedAt       pgtype.Timestamptz
	DurationSeconds int32
	PlayCount       int32
	SongCount       int32
	Genre           string
}

type genresSubsonicResponse struct {
	baseResponse
	Genres genresEntry `json:"genres" xml:"genres"`
}

type genresEntry struct {
	Genre []genreItem `json:"genre,omitempty" xml:"genre"`
}

type genreItem struct {
	Value      string `json:"value" xml:"value,attr"`
	SongCount  int    `json:"songCount" xml:"songCount,attr"`
	AlbumCount int    `json:"albumCount" xml:"albumCount,attr"`
}

func (h *Handler) GetAlbumListHandler(w http.ResponseWriter, r *http.Request) {
	h.albumList(w, r, false)
}

func (h *Handler) GetLegacyAlbumListHandler(w http.ResponseWriter, r *http.Request) {
	h.albumList(w, r, true)
}

func (h *Handler) albumList(w http.ResponseWriter, r *http.Request, legacy bool) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	listType, ok := requiredParam(w, r, "type")
	if !ok {
		return
	}

	size := boundedSize(r, "size", 10, 500)
	offset := intParam(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}

	fromYear := intParam(r, "fromYear", 0)
	toYear := intParam(r, "toYear", 0)
	genre := param(r, "genre")

	switch listType {
	case "random", "newest", "highest", "frequent", "recent",
		"alphabeticalByName", "alphabeticalByArtist", "starred":
	case "byYear":
		if param(r, "fromYear") == "" || param(r, "toYear") == "" {
			writeError(w, r, rest.CodeMissingParameter, "type=byYear requires fromYear and toYear")
			return
		}
	case "byGenre":
		if genre == "" {
			writeError(w, r, rest.CodeMissingParameter, "type=byGenre requires genre")
			return
		}
	default:
		writeError(w, r, rest.CodeGeneric, "invalid type")
		return
	}

	rows, err := h.albumListRows(r.Context(), user.ID, listType, int32(size), int32(offset), fromYear, toYear, genre)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	starred, err := h.starredItemTimes(r.Context(), user.ID, "album")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	ratings, err := h.ratingsByType(r.Context(), user.ID, "album")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	artistNames := make(map[string]string)
	artistName := func(id pgtype.UUID) string {
		key := id.String()
		if name, ok := artistNames[key]; ok {
			return name
		}
		name := ""
		if artist, err := h.Queries.GetArtist(r.Context(), id); err == nil {
			name = artist.Name
		}
		artistNames[key] = name
		return name
	}

	if legacy {
		items := make([]legacyChild, 0, len(rows))
		for _, row := range rows {
			year := 0
			if row.ReleaseYear.Valid {
				year = int(row.ReleaseYear.Int32)
			}
			items = append(items, legacyChild{
				ID:         row.ID.String(),
				Parent:     row.ArtistID.String(),
				Title:      row.Title,
				Album:      row.Title,
				Name:       row.Title,
				IsDir:      true,
				CoverArt:   row.ID.String(),
				SongCount:  int(row.SongCount),
				Created:    &row.CreatedAt.Time,
				Duration:   int(row.DurationSeconds),
				PlayCount:  int(row.PlayCount),
				ArtistID:   row.ArtistID.String(),
				Artist:     artistName(row.ArtistID),
				Year:       year,
				Genre:      row.Genre,
				Starred:    starredAt(starred, row.ID.String()),
				UserRating: ratingFor(ratings, row.ID.String()),
			})
		}
		encodeResponse(w, r, albumListLegacySubsonicResponse{
			baseResponse: newBaseResponse(),
			AlbumList:    albumListLegacyEntry{Album: items},
		})
		return
	}

	items := make([]albumListItem, 0, len(rows))
	for _, row := range rows {
		year := 0
		if row.ReleaseYear.Valid {
			year = int(row.ReleaseYear.Int32)
		}
		items = append(items, albumListItem{
			ID:         row.ID.String(),
			Name:       row.Title,
			CoverArt:   row.ID.String(),
			SongCount:  int(row.SongCount),
			Created:    row.CreatedAt.Time,
			Duration:   int(row.DurationSeconds),
			PlayCount:  int(row.PlayCount),
			ArtistID:   row.ArtistID.String(),
			Artist:     artistName(row.ArtistID),
			Year:       year,
			Genre:      row.Genre,
			Starred:    starredAt(starred, row.ID.String()),
			UserRating: ratingFor(ratings, row.ID.String()),
		})
	}

	encodeResponse(w, r, albumListSubsonicResponse{
		baseResponse: newBaseResponse(),
		AlbumList2:   albumListEntry{Album: items},
	})
}

func (h *Handler) albumListRows(
	ctx context.Context,
	userID pgtype.UUID,
	listType string,
	size, offset int32,
	fromYear, toYear int,
	genre string,
) ([]albumRow, error) {
	var albums []albumRow

	switch listType {
	case "random":
		rows, err := h.Queries.ListAlbumsRandom(ctx, sqlc.ListAlbumsRandomParams{Limit: size, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			albums = append(albums, albumRow(row))
		}
	case "newest":
		rows, err := h.Queries.ListAlbumsNewest(ctx, sqlc.ListAlbumsNewestParams{Limit: size, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			albums = append(albums, albumRow(row))
		}
	case "highest":
		rows, err := h.Queries.ListAlbumsHighestRated(ctx, sqlc.ListAlbumsHighestRatedParams{
			UserID: userID, Limit: size, Offset: offset,
		})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			albums = append(albums, albumRow(row))
		}
	case "frequent":
		rows, err := h.Queries.ListAlbumsFrequent(ctx, sqlc.ListAlbumsFrequentParams{Limit: size, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			albums = append(albums, albumRow(row))
		}
	case "recent":
		rows, err := h.Queries.ListAlbumsRecent(ctx, sqlc.ListAlbumsRecentParams{Limit: size, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			albums = append(albums, albumRow(row))
		}
	case "alphabeticalByName":
		rows, err := h.Queries.ListAlbumsAlphabetical(ctx, sqlc.ListAlbumsAlphabeticalParams{Limit: size, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			albums = append(albums, albumRow(row))
		}
	case "alphabeticalByArtist":
		rows, err := h.Queries.ListAlbumsAlphabeticalByArtist(ctx, sqlc.ListAlbumsAlphabeticalByArtistParams{Limit: size, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			albums = append(albums, albumRow(row))
		}
	case "starred":
		rows, err := h.Queries.ListAlbumsStarred(ctx, sqlc.ListAlbumsStarredParams{
			UserID: userID, Limit: size, Offset: offset,
		})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			albums = append(albums, albumRow(row))
		}
	case "byYear":
		if fromYear > toYear {
			fromYear, toYear = toYear, fromYear
		}
		rows, err := h.Queries.ListAlbumsByYear(ctx, sqlc.ListAlbumsByYearParams{
			ReleaseYear:   pgtype.Int4{Int32: int32(fromYear), Valid: true},
			ReleaseYear_2: pgtype.Int4{Int32: int32(toYear), Valid: true},
			Limit:         size,
			Offset:        offset,
		})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			albums = append(albums, albumRow(row))
		}
	case "byGenre":
		rows, err := h.Queries.ListAlbumsByGenre(ctx, sqlc.ListAlbumsByGenreParams{
			Genre: genre, Limit: size, Offset: offset,
		})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			albums = append(albums, albumRow(row))
		}
	default:
		return nil, errInvalidAlbumListType
	}

	return albums, nil
}

var errInvalidAlbumListType = errors.New("invalid album list type")

func (h *Handler) GetGenresHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := h.Queries.ListGenres(r.Context())
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	items := make([]genreItem, 0, len(rows))
	for _, g := range rows {
		items = append(items, genreItem{
			Value:      g.Genre,
			SongCount:  int(g.SongCount),
			AlbumCount: int(g.AlbumCount),
		})
	}

	encodeResponse(w, r, genresSubsonicResponse{
		baseResponse: newBaseResponse(),
		Genres:       genresEntry{Genre: items},
	})
}
