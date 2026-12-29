package subsonic

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type search2SubsonicResponse struct {
	baseResponse
	SearchResult2 searchResult2 `json:"searchResult2" xml:"searchResult2"`
}

type searchResult2 struct {
	Artist []artistEntry `json:"artist,omitempty" xml:"artist"`
	Album  []legacyChild `json:"album,omitempty" xml:"album"`
	Song   []songEntry   `json:"song,omitempty" xml:"song"`
}

type searchSubsonicResponse struct {
	baseResponse
	SearchResult searchResult `json:"searchResult" xml:"searchResult"`
}

type searchResult struct {
	Match []any `json:"match,omitempty" xml:"match"`
}

type searchRequest struct {
	artistTerm, albumTerm, titleTerm      string
	artistLimit, albumLimit, songLimit    int
	artistOffset, albumOffset, songOffset int
	// matchAll makes an empty term list every item; search2/search3 document
	// that behaviour, while the legacy search endpoint treats an absent term
	// as "no results".
	matchAll bool
}

type searchData struct {
	artists []artistEntry
	albums  []albumEntry
	songs   []songEntry
}

func (h *Handler) GetSearchHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	data, err := h.runSearch(r.Context(), user, pagedSearchRequest(r))
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, search3SubsonicResponse{
		baseResponse: newBaseResponse(),
		SearchResult3: searchResult3{
			Artist: data.artists,
			Album:  data.albums,
			Song:   data.songs,
		},
	})
}

func (h *Handler) GetSearch2Handler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	data, err := h.runSearch(r.Context(), user, pagedSearchRequest(r))
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	albums := make([]legacyChild, 0, len(data.albums))
	for _, album := range data.albums {
		albums = append(albums, legacyAlbumChild(album))
	}

	encodeResponse(w, r, search2SubsonicResponse{
		baseResponse: newBaseResponse(),
		SearchResult2: searchResult2{
			Artist: data.artists,
			Album:  albums,
			Song:   data.songs,
		},
	})
}

// GetLegacySearchHandler implements the deprecated search endpoint, which
// returns one flat list of Child entries instead of separate sections.
func (h *Handler) GetLegacySearchHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	count := boundedSize(r, "count", 20, 500)
	offset := intParam(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}

	anyTerm := param(r, "any")
	request := searchRequest{
		artistTerm:  firstNonEmpty(param(r, "artist"), anyTerm),
		albumTerm:   firstNonEmpty(param(r, "album"), anyTerm),
		titleTerm:   firstNonEmpty(param(r, "title"), anyTerm),
		artistLimit: count + offset,
		albumLimit:  count + offset,
		songLimit:   count + offset,
	}

	data, err := h.runSearch(r.Context(), user, request)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	matches := make([]any, 0, len(data.artists)+len(data.albums)+len(data.songs))
	for _, artist := range data.artists {
		matches = append(matches, legacyArtistChild(artist))
	}
	for _, album := range data.albums {
		matches = append(matches, legacyAlbumChild(album))
	}
	for _, song := range data.songs {
		matches = append(matches, song)
	}

	if offset >= len(matches) {
		matches = nil
	} else {
		matches = matches[offset:]
	}
	if count < len(matches) {
		matches = matches[:count]
	}

	encodeResponse(w, r, searchSubsonicResponse{
		baseResponse: newBaseResponse(),
		SearchResult: searchResult{Match: matches},
	})
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// pagedSearchRequest reads the search2/search3 parameters. An empty or
// missing query lists the whole library, as OpenSubsonic requires for offline
// sync; clients such as Feishin rely on it to page their library views.
func pagedSearchRequest(r *http.Request) searchRequest {
	return searchRequest{
		artistTerm:   searchQuery(r),
		albumTerm:    searchQuery(r),
		titleTerm:    searchQuery(r),
		matchAll:     true,
		artistLimit:  boundedSize(r, "artistCount", 20, 500),
		albumLimit:   boundedSize(r, "albumCount", 20, 500),
		songLimit:    boundedSize(r, "songCount", 20, 500),
		artistOffset: nonNegativeParam(r, "artistOffset"),
		albumOffset:  nonNegativeParam(r, "albumOffset"),
		songOffset:   nonNegativeParam(r, "songOffset"),
	}
}

// searchQuery normalizes the two empty-query spellings in use: an empty value
// and the literal `""` from the OpenSubsonic example (which Feishin sends).
func searchQuery(r *http.Request) string {
	if value := param(r, "query"); value != `""` {
		return value
	}
	return ""
}

func nonNegativeParam(r *http.Request, name string) int {
	value := intParam(r, name, 0)
	if value < 0 {
		return 0
	}
	return value
}

// matches reports whether a section should be queried: an explicit term, or
// any term at all when the endpoint lists the whole library.
func (request searchRequest) matches(term string) bool {
	return request.matchAll || term != ""
}

// runSearch executes the per-section queries and attaches the user's starred
// and rating state.
func (h *Handler) runSearch(ctx context.Context, user sqlc.User, request searchRequest) (searchData, error) {
	var data searchData

	if request.matches(request.artistTerm) && request.artistLimit > 0 {
		rows, err := h.Queries.SearchArtists(ctx, sqlc.SearchArtistsParams{
			Query:     request.artistTerm,
			RowLimit:  int32(request.artistLimit),
			RowOffset: int32(request.artistOffset),
		})
		if err != nil {
			return data, err
		}
		starred, err := h.starredItemTimes(ctx, user.ID, "artist")
		if err != nil {
			return data, err
		}
		ratings, err := h.ratingsByType(ctx, user.ID, "artist")
		if err != nil {
			return data, err
		}
		artistIDs := make([]pgtype.UUID, len(rows))
		for i, row := range rows {
			artistIDs[i] = row.ID
		}
		albumCounts, err := h.albumCountsByArtistIDs(ctx, artistIDs)
		if err != nil {
			return data, err
		}
		for _, row := range rows {
			data.artists = append(data.artists, newArtistEntry(
				row.ID, row.Name, row.ImageUrl, albumCounts[row.ID.String()],
				starredAt(starred, row.ID.String()), ratingFor(ratings, row.ID.String()),
			))
		}
	}

	if request.matches(request.albumTerm) && request.albumLimit > 0 {
		rows, err := h.Queries.SearchAlbums(ctx, sqlc.SearchAlbumsParams{
			Query:     request.albumTerm,
			RowLimit:  int32(request.albumLimit),
			RowOffset: int32(request.albumOffset),
		})
		if err != nil {
			return data, err
		}
		starred, err := h.starredItemTimes(ctx, user.ID, "album")
		if err != nil {
			return data, err
		}
		ratings, err := h.ratingsByType(ctx, user.ID, "album")
		if err != nil {
			return data, err
		}
		artistNames := make(map[string]string)
		for _, row := range rows {
			key := row.ArtistID.String()
			artistName, ok := artistNames[key]
			if !ok {
				if artist, err := h.Queries.GetArtist(ctx, row.ArtistID); err == nil {
					artistName = artist.Name
				}
				artistNames[key] = artistName
			}
			stats, err := h.Queries.GetAlbumWithStats(ctx, row.ID)
			if err != nil {
				return data, err
			}
			data.albums = append(data.albums, newAlbumEntry(row, artistName, int(stats.DurationSeconds), int(stats.SongCount), stats.CreatedAt.Time, entryAnnotations{
				Starred:    starredAt(starred, row.ID.String()),
				UserRating: ratingFor(ratings, row.ID.String()),
			}))
		}
	}

	if request.matches(request.titleTerm) && request.songLimit > 0 {
		rows, err := h.Queries.SearchTracks(ctx, sqlc.SearchTracksParams{
			Query:     request.titleTerm,
			RowLimit:  int32(request.songLimit),
			RowOffset: int32(request.songOffset),
		})
		if err != nil {
			return data, err
		}
		data.songs, err = h.songEntries(ctx, user.ID, rows)
		if err != nil {
			return data, err
		}
		// Only the first page: later offsets count library rows.
		if request.songOffset == 0 {
			data.songs = append(data.songs, h.externalSongEntries(ctx, user, request.titleTerm, request.songLimit-len(data.songs))...)
		}
	}

	return data, nil
}
