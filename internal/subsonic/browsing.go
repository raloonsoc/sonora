package subsonic

import (
	"net/http"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

// Artist types
type artistsSubsonicResponse struct {
	baseResponse
	Artists artistElement `json:"artists" xml:"artists"`
}

type artistElement struct {
	IgnoredArticles string         `json:"ignoredArticles" xml:"ignoredArticles,attr"`
	Index           []artistsIndex `json:"index,omitempty" xml:"index"`
}

type artistsIndex struct {
	Name    string        `json:"name" xml:"name,attr"`
	Artists []artistEntry `json:"artist,omitempty" xml:"artist"`
}

type artistEntry struct {
	ID             string     `json:"id" xml:"id,attr"`
	Name           string     `json:"name" xml:"name,attr"`
	CoverArt       string     `json:"coverArt,omitempty" xml:"coverArt,attr,omitempty"`
	ArtistImageUrl string     `json:"artistImageUrl,omitempty" xml:"artistImageUrl,attr,omitempty"`
	AlbumCount     int        `json:"albumCount" xml:"albumCount,attr"`
	Starred        *time.Time `json:"starred,omitempty" xml:"starred,attr,omitempty"`
	UserRating     int        `json:"userRating,omitempty" xml:"userRating,attr,omitempty"`
}

// Song types
type songSubsonicResponse struct {
	baseResponse
	Song songEntry `json:"song" xml:"song"`
}

// Album types
type albumSubsonicResponse struct {
	baseResponse
	Album albumWithSongs `json:"album" xml:"album"`
}

type albumWithSongs struct {
	ID         string      `json:"id" xml:"id,attr"`
	Parent     string      `json:"parent" xml:"parent,attr"`
	Album      string      `json:"album" xml:"album,attr"`
	Title      string      `json:"title" xml:"title,attr"`
	Name       string      `json:"name" xml:"name,attr"`
	IsDir      bool        `json:"isDir" xml:"isDir,attr"`
	CoverArt   string      `json:"coverArt" xml:"coverArt,attr"`
	SongCount  int         `json:"songCount" xml:"songCount,attr"`
	Created    time.Time   `json:"created" xml:"created,attr"`
	Duration   int         `json:"duration" xml:"duration,attr"`
	PlayCount  int         `json:"playCount" xml:"playCount,attr"`
	ArtistID   string      `json:"artistId" xml:"artistId,attr"`
	Artist     string      `json:"artist" xml:"artist,attr"`
	Year       int         `json:"year" xml:"year,attr"`
	Genre      string      `json:"genre" xml:"genre,attr"`
	Song       []songEntry `json:"song" xml:"song"`
	Starred    *time.Time  `json:"starred,omitempty" xml:"starred,attr,omitempty"`
	UserRating int         `json:"userRating,omitempty" xml:"userRating,attr,omitempty"`
}

type replayGainEntry struct {
	TrackGain    *float64 `json:"trackGain,omitempty" xml:"trackGain,attr,omitempty"`
	AlbumGain    *float64 `json:"albumGain,omitempty" xml:"albumGain,attr,omitempty"`
	TrackPeak    *float64 `json:"trackPeak,omitempty" xml:"trackPeak,attr,omitempty"`
	AlbumPeak    *float64 `json:"albumPeak,omitempty" xml:"albumPeak,attr,omitempty"`
	BaseGain     *float64 `json:"baseGain,omitempty" xml:"baseGain,attr,omitempty"`
	FallbackGain *float64 `json:"fallbackGain,omitempty" xml:"fallbackGain,attr,omitempty"`
}

type songEntry struct {
	ID            string           `json:"id" xml:"id,attr"`
	Parent        string           `json:"parent,omitempty" xml:"parent,attr,omitempty"`
	Title         string           `json:"title" xml:"title,attr"`
	IsDir         bool             `json:"isDir" xml:"isDir,attr"`
	IsVideo       bool             `json:"isVideo" xml:"isVideo,attr"`
	Type          string           `json:"type" xml:"type,attr"`
	AlbumID       string           `json:"albumId,omitempty" xml:"albumId,attr,omitempty"`
	Album         string           `json:"album" xml:"album,attr"`
	ArtistID      string           `json:"artistId,omitempty" xml:"artistId,attr,omitempty"`
	Artist        string           `json:"artist" xml:"artist,attr"`
	CoverArt      string           `json:"coverArt,omitempty" xml:"coverArt,attr,omitempty"`
	Duration      int              `json:"duration" xml:"duration,attr"`
	BitRate       int              `json:"bitRate" xml:"bitRate,attr"`
	BitDepth      int              `json:"bitDepth" xml:"bitDepth,attr"`
	SamplingRate  int              `json:"samplingRate" xml:"samplingRate,attr"`
	ChannelCount  int              `json:"channelCount" xml:"channelCount,attr"`
	Track         int              `json:"track,omitempty" xml:"track,attr,omitempty"`
	Year          int              `json:"year" xml:"year,attr"`
	Genre         string           `json:"genre" xml:"genre,attr"`
	Size          int              `json:"size" xml:"size,attr"`
	DiscNumber    int              `json:"discNumber,omitempty" xml:"discNumber,attr,omitempty"`
	Suffix        string           `json:"suffix" xml:"suffix,attr"`
	ContentType   string           `json:"contentType" xml:"contentType,attr"`
	Path          string           `json:"path" xml:"path,attr"`
	Artists       []artistID3Ref   `json:"artists,omitempty" xml:"artists"`
	DisplayArtist string           `json:"displayArtist" xml:"displayArtist,attr"`
	Starred       *time.Time       `json:"starred,omitempty" xml:"starred,attr,omitempty"`
	UserRating    int              `json:"userRating,omitempty" xml:"userRating,attr,omitempty"`
	ReplayGain    *replayGainEntry `json:"replayGain,omitempty" xml:"replayGain,omitempty"`
}

type artistID3Ref struct {
	ID   string `json:"id" xml:"id,attr"`
	Name string `json:"name" xml:"name,attr"`
}

type albumEntry struct {
	Album      string     `json:"album" xml:"album,attr"`
	Artist     string     `json:"artist" xml:"artist,attr"`
	ArtistID   string     `json:"artistId" xml:"artistId,attr"`
	CoverArt   string     `json:"coverArt" xml:"coverArt,attr"`
	Duration   int        `json:"duration" xml:"duration,attr"`
	ID         string     `json:"id" xml:"id,attr"`
	Name       string     `json:"name" xml:"name,attr"`
	SongCount  int        `json:"songCount" xml:"songCount,attr"`
	Created    time.Time  `json:"created" xml:"created,attr"`
	Starred    *time.Time `json:"starred,omitempty" xml:"starred,attr,omitempty"`
	UserRating int        `json:"userRating,omitempty" xml:"userRating,attr,omitempty"`
}

// ArtistWithAlbums types
type artistWithAlbumsSubsonicResponse struct {
	baseResponse
	Artist artistWithAlbums `json:"artist" xml:"artist"`
}

type artistWithAlbums struct {
	artistEntry
	Album []albumEntry `json:"album,omitempty" xml:"album"`
}

// Search3 types
type search3SubsonicResponse struct {
	baseResponse
	SearchResult3 searchResult3 `json:"searchResult3" xml:"searchResult3"`
}

type searchResult3 struct {
	Artist []artistEntry `json:"artist,omitempty" xml:"artist"`
	Album  []albumEntry  `json:"album,omitempty" xml:"album"`
	Song   []songEntry   `json:"song,omitempty" xml:"song"`
}

func (h *Handler) GetArtistsHandler(w http.ResponseWriter, r *http.Request) {
	artists, err := h.Queries.ListArtists(r.Context())
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	starredTimes, err := h.starredItemTimes(r.Context(), user.ID, "artist")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	ratings, err := h.ratingsByType(r.Context(), user.ID, "artist")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	artistIDs := make([]pgtype.UUID, len(artists))
	for i, a := range artists {
		artistIDs[i] = a.ID
	}
	albumCounts, err := h.albumCountsByArtistIDs(r.Context(), artistIDs)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	grouped := make(map[string][]artistEntry)
	for _, a := range artists {
		letter := artistIndexName(a.Name)
		grouped[letter] = append(grouped[letter], newArtistEntry(
			a.ID, a.Name, a.ImageUrl, albumCounts[a.ID.String()], starredAt(starredTimes, a.ID.String()), ratingFor(ratings, a.ID.String()),
		))
	}
	letters := make([]string, 0, len(grouped))
	for letter := range grouped {
		letters = append(letters, letter)
	}
	sort.Strings(letters)

	var index []artistsIndex
	for _, letter := range letters {
		index = append(index, artistsIndex{
			Name:    letter,
			Artists: grouped[letter],
		})
	}

	encodeResponse(w, r, artistsSubsonicResponse{
		baseResponse: newBaseResponse(),
		Artists: artistElement{
			IgnoredArticles: ignoredArticles,
			Index:           index,
		},
	})
}

func (h *Handler) GetAlbumHandler(w http.ResponseWriter, r *http.Request) {
	albumId, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}

	album, err := h.Queries.GetAlbumWithStats(r.Context(), albumId)
	if err != nil {
		writeError(w, r, rest.CodeDataNotFound, "album not found")
		return
	}

	artist, err := h.Queries.GetArtist(r.Context(), album.ArtistID)
	if err != nil {
		writeError(w, r, rest.CodeDataNotFound, "artist not found")
		return
	}

	tracks, err := h.Queries.ListTracksByAlbum(r.Context(), album.ID)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	year := 0
	if album.ReleaseYear.Valid {
		year = int(album.ReleaseYear.Int32)
	}

	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	var albumStarred *time.Time
	if starredAt, err := h.Queries.GetStarredAt(r.Context(), sqlc.GetStarredAtParams{
		UserID:   user.ID,
		ItemType: "album",
		ItemID:   album.ID,
	}); err == nil {
		albumStarred = &starredAt.Time
	}

	albumRating := h.userRating(r.Context(), user.ID, "album", album.ID)

	songs, err := h.songEntries(r.Context(), user.ID, tracks)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	albumComplete := albumWithSongs{
		ID:         album.ID.String(),
		Parent:     artist.ID.String(),
		Album:      album.Title,
		Title:      album.Title,
		Name:       album.Title,
		IsDir:      true,
		CoverArt:   album.ID.String(),
		SongCount:  len(songs),
		Created:    album.CreatedAt.Time,
		Duration:   int(album.DurationSeconds),
		PlayCount:  int(album.PlayCount),
		Artist:     artist.Name,
		ArtistID:   artist.ID.String(),
		Year:       year,
		Genre:      album.Genre,
		Song:       songs,
		Starred:    albumStarred,
		UserRating: albumRating,
	}

	encodeResponse(w, r, albumSubsonicResponse{
		baseResponse: newBaseResponse(),
		Album:        albumComplete,
	})
}

func (h *Handler) GetSongHandler(w http.ResponseWriter, r *http.Request) {
	trackId, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}

	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	track, err := h.Queries.GetTrack(r.Context(), trackId)
	if err != nil {
		if h.canImport(user) {
			if song, err := h.Importer.Song(r.Context(), trackId); err == nil {
				encodeResponse(w, r, songSubsonicResponse{
					baseResponse: newBaseResponse(),
					Song:         newExternalSongEntry(song),
				})
				return
			}
		}
		writeError(w, r, rest.CodeDataNotFound, "song not found")
		return
	}

	songs, err := h.songEntries(r.Context(), user.ID, []sqlc.Track{track})
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, songSubsonicResponse{
		baseResponse: newBaseResponse(),
		Song:         songs[0],
	})
}

func (h *Handler) GetArtistHandler(w http.ResponseWriter, r *http.Request) {
	artistId, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}

	artist, err := h.Queries.GetArtist(r.Context(), artistId)
	if err != nil {
		writeError(w, r, rest.CodeDataNotFound, "artist not found")
		return
	}

	albums, err := h.Queries.ListAlbumsByArtist(r.Context(), artistId)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	albumRatings, err := h.ratingsByType(r.Context(), user.ID, "album")
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	items := make([]albumEntry, 0, len(albums))
	for _, a := range albums {
		stats, err := h.Queries.GetAlbumWithStats(r.Context(), a.ID)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
		items = append(items, newAlbumEntry(a, artist.Name, int(stats.DurationSeconds), int(stats.SongCount), stats.CreatedAt.Time, entryAnnotations{
			UserRating: ratingFor(albumRatings, a.ID.String()),
		}))
	}

	var starred *time.Time
	if starredAt, err := h.Queries.GetStarredAt(r.Context(), sqlc.GetStarredAtParams{
		UserID:   user.ID,
		ItemType: "artist",
		ItemID:   artist.ID,
	}); err == nil {
		starred = &starredAt.Time
	}

	entry := newArtistEntry(
		artist.ID, artist.Name, artist.ImageUrl, len(items), starred,
		h.userRating(r.Context(), user.ID, "artist", artist.ID),
	)

	encodeResponse(w, r, artistWithAlbumsSubsonicResponse{
		baseResponse: newBaseResponse(),
		Artist: artistWithAlbums{
			artistEntry: entry,
			Album:       items,
		},
	})
}
