package subsonic

import (
	"context"
	"errors"
	"log/slog"
	"math/rand"
	"net/http"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/deezer"
	"github.com/raloonsoc/sonora/internal/rest"
)

const maxInfoCount = 500

type artistInfoSubsonicResponse struct {
	baseResponse
	ArtistInfo artistInfoEntry `json:"artistInfo" xml:"artistInfo"`
}

type artistInfo2SubsonicResponse struct {
	baseResponse
	ArtistInfo2 artistInfoEntry `json:"artistInfo2" xml:"artistInfo2"`
}

type artistInfoEntry struct {
	Biography      string               `json:"biography" xml:"biography"`
	SmallImageURL  string               `json:"smallImageUrl,omitempty" xml:"smallImageUrl,omitempty"`
	MediumImageURL string               `json:"mediumImageUrl,omitempty" xml:"mediumImageUrl,omitempty"`
	LargeImageURL  string               `json:"largeImageUrl,omitempty" xml:"largeImageUrl,omitempty"`
	SimilarArtist  []similarArtistEntry `json:"similarArtist,omitempty" xml:"similarArtist,omitempty"`
}

type similarArtistEntry struct {
	ID             string `json:"id,omitempty" xml:"id,attr,omitempty"`
	Name           string `json:"name" xml:"name,attr"`
	CoverArt       string `json:"coverArt,omitempty" xml:"coverArt,attr,omitempty"`
	ArtistImageURL string `json:"artistImageUrl,omitempty" xml:"artistImageUrl,attr,omitempty"`
}

type albumInfoSubsonicResponse struct {
	baseResponse
	AlbumInfo albumInfoEntry `json:"albumInfo" xml:"albumInfo"`
}

type albumInfo2SubsonicResponse struct {
	baseResponse
	AlbumInfo albumInfoEntry `json:"albumInfo" xml:"albumInfo"`
}

type albumInfoEntry struct {
	Notes          string `json:"notes" xml:"notes"`
	SmallImageURL  string `json:"smallImageUrl,omitempty" xml:"smallImageUrl,omitempty"`
	MediumImageURL string `json:"mediumImageUrl,omitempty" xml:"mediumImageUrl,omitempty"`
	LargeImageURL  string `json:"largeImageUrl,omitempty" xml:"largeImageUrl,omitempty"`
}

type similarSongsSubsonicResponse struct {
	baseResponse
	SimilarSongs songListElement `json:"similarSongs" xml:"similarSongs"`
}

type similarSongs2SubsonicResponse struct {
	baseResponse
	SimilarSongs2 songListElement `json:"similarSongs2" xml:"similarSongs2"`
}

type topSongsSubsonicResponse struct {
	baseResponse
	TopSongs songListElement `json:"topSongs" xml:"topSongs"`
}

type songSeed struct {
	artist sqlc.Artist
	genre  string
}

func (h *Handler) GetArtistInfoHandler(w http.ResponseWriter, r *http.Request) {
	h.artistInfo(w, r, false)
}

func (h *Handler) GetArtistInfo2Handler(w http.ResponseWriter, r *http.Request) {
	h.artistInfo(w, r, true)
}

func (h *Handler) artistInfo(w http.ResponseWriter, r *http.Request, v2 bool) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	if _, ok := currentUser(w, r); !ok {
		return
	}

	artist, err := h.artistByAnyID(r.Context(), id)
	if err != nil {
		h.writeInfoLookupError(w, r, err, "artist not found")
		return
	}

	count := boundedSize(r, "count", 20, maxInfoCount)
	info := h.buildArtistInfo(r.Context(), artist, count, paramBool(r, "includeNotPresent"))
	if v2 {
		encodeResponse(w, r, artistInfo2SubsonicResponse{
			baseResponse: newBaseResponse(),
			ArtistInfo2:  info,
		})
		return
	}
	encodeResponse(w, r, artistInfoSubsonicResponse{
		baseResponse: newBaseResponse(),
		ArtistInfo:   info,
	})
}

func (h *Handler) buildArtistInfo(ctx context.Context, artist sqlc.Artist, count int, includeNotPresent bool) artistInfoEntry {
	info := artistInfoEntry{}
	if artist.ImageUrl != "" {
		info.SmallImageURL = artist.ImageUrl
		info.MediumImageURL = artist.ImageUrl
		info.LargeImageURL = artist.ImageUrl
	}
	if !h.externalInfo() {
		return info
	}

	deezerArtist, err := h.ensureDeezerArtist(ctx, artist)
	if err != nil {
		slog.Warn("subsonic: fetching Deezer artist info failed", "artist", artist.Name, "error", err)
		return info
	}
	if deezerArtist == nil {
		return info
	}

	if info.SmallImageURL == "" {
		info.SmallImageURL = deezerArtist.SmallImage()
	}
	if info.MediumImageURL == "" {
		info.MediumImageURL = deezerArtist.MediumImage()
	}
	if info.LargeImageURL == "" {
		info.LargeImageURL = deezerArtist.LargeImage()
	}

	if count <= 0 {
		return info
	}
	related, err := h.Deezer.RelatedArtists(ctx, deezerArtist.ID, count)
	if err != nil {
		slog.Warn("subsonic: fetching related artists failed", "artist", artist.Name, "error", err)
		return info
	}
	local, err := h.localArtistsByName(ctx)
	if err != nil {
		slog.Warn("subsonic: listing local artists failed", "error", err)
		return info
	}

	info.SimilarArtist = make([]similarArtistEntry, 0, len(related))
	for _, candidate := range related {
		if len(info.SimilarArtist) >= count {
			break
		}
		localArtist, ok := local[strings.ToLower(deezer.NormalizeName(candidate.Name))]
		if ok {
			entry := similarArtistEntry{ID: localArtist.ID.String(), Name: localArtist.Name}
			if localArtist.ImageUrl != "" {
				entry.CoverArt = localArtist.ID.String()
				entry.ArtistImageURL = localArtist.ImageUrl
			}
			info.SimilarArtist = append(info.SimilarArtist, entry)
			continue
		}
		if includeNotPresent {
			info.SimilarArtist = append(info.SimilarArtist, similarArtistEntry{Name: candidate.Name})
		}
	}
	return info
}

func (h *Handler) GetAlbumInfoHandler(w http.ResponseWriter, r *http.Request) {
	h.albumInfo(w, r, false)
}

func (h *Handler) GetAlbumInfo2Handler(w http.ResponseWriter, r *http.Request) {
	h.albumInfo(w, r, true)
}

func (h *Handler) albumInfo(w http.ResponseWriter, r *http.Request, v2 bool) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	if _, ok := currentUser(w, r); !ok {
		return
	}

	album, err := h.albumByAnyID(r.Context(), id)
	if err != nil {
		h.writeInfoLookupError(w, r, err, "album not found")
		return
	}

	info := albumInfoEntry{}
	if album.CoverArtPath != "" {
		info.SmallImageURL = h.imageURL(r, album.ID)
		info.MediumImageURL = info.SmallImageURL
		info.LargeImageURL = info.SmallImageURL
	}
	if h.externalInfo() {
		h.addDeezerAlbumImage(r.Context(), album, &info)
	}

	if v2 {
		encodeResponse(w, r, albumInfo2SubsonicResponse{
			baseResponse: newBaseResponse(),
			AlbumInfo:    info,
		})
		return
	}
	encodeResponse(w, r, albumInfoSubsonicResponse{
		baseResponse: newBaseResponse(),
		AlbumInfo:    info,
	})
}

func (h *Handler) addDeezerAlbumImage(ctx context.Context, album sqlc.Album, info *albumInfoEntry) {
	artist, err := h.Queries.GetArtist(ctx, album.ArtistID)
	if err != nil {
		return
	}
	match, err := h.Deezer.SearchAlbum(ctx, artist.Name, album.Title)
	if err != nil {
		slog.Warn("subsonic: searching Deezer album failed", "album", album.Title, "error", err)
		return
	}
	if match == nil {
		return
	}
	if info.SmallImageURL == "" {
		info.SmallImageURL = firstNonEmpty(match.CoverSmall, match.CoverMedium, match.CoverBig)
	}
	if info.MediumImageURL == "" {
		info.MediumImageURL = firstNonEmpty(match.CoverMedium, match.CoverBig, match.CoverXL)
	}
	if large := match.LargeCover(); large != "" {
		info.LargeImageURL = large
	}
}

func (h *Handler) GetSimilarSongsHandler(w http.ResponseWriter, r *http.Request) {
	h.similarSongs(w, r, false)
}

func (h *Handler) GetSimilarSongs2Handler(w http.ResponseWriter, r *http.Request) {
	h.similarSongs(w, r, true)
}

func (h *Handler) similarSongs(w http.ResponseWriter, r *http.Request, v2 bool) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	seed, err := h.similarSeed(r.Context(), id)
	if err != nil {
		h.writeInfoLookupError(w, r, err, "artist not found")
		return
	}
	count := boundedSize(r, "count", 50, maxInfoCount)

	tracks, err := h.similarTracks(r.Context(), seed, count)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	songs, err := h.songEntries(r.Context(), user.ID, tracks)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	element := songListElement{Song: songs}
	if v2 {
		encodeResponse(w, r, similarSongs2SubsonicResponse{
			baseResponse:  newBaseResponse(),
			SimilarSongs2: element,
		})
		return
	}
	encodeResponse(w, r, similarSongsSubsonicResponse{
		baseResponse: newBaseResponse(),
		SimilarSongs: element,
	})
}

func (h *Handler) similarTracks(ctx context.Context, seed songSeed, count int) ([]sqlc.Track, error) {
	if count <= 0 {
		return nil, nil
	}
	if h.externalInfo() {
		deezerArtist, err := h.ensureDeezerArtist(ctx, seed.artist)
		if err != nil {
			slog.Warn("subsonic: similar songs Deezer lookup failed", "artist", seed.artist.Name, "error", err)
		} else if deezerArtist != nil {
			tracks, err := h.deezerRelatedTracks(ctx, seed, deezerArtist.ID, count)
			if err != nil {
				slog.Warn("subsonic: similar songs related-artist lookup failed", "artist", seed.artist.Name, "error", err)
			} else if len(tracks) > 0 {
				return tracks, nil
			}
		}
	}
	return h.fallbackSimilarTracks(ctx, seed, count)
}

func (h *Handler) deezerRelatedTracks(ctx context.Context, seed songSeed, deezerArtistID int64, count int) ([]sqlc.Track, error) {
	related, err := h.Deezer.RelatedArtists(ctx, deezerArtistID, 25)
	if err != nil {
		return nil, err
	}
	local, err := h.localArtistsByName(ctx)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	candidates := make([]sqlc.Track, 0, count)
	add := func(tracks []sqlc.Track) {
		for _, track := range tracks {
			key := track.ID.String()
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			candidates = append(candidates, track)
		}
	}

	seedTracks, err := h.Queries.ListTracksByArtistIDIncludingFeatured(ctx, seed.artist.ID)
	if err != nil {
		return nil, err
	}
	add(seedTracks)
	for _, candidate := range related {
		localArtist, ok := local[strings.ToLower(deezer.NormalizeName(candidate.Name))]
		if !ok || localArtist.ID.String() == seed.artist.ID.String() {
			continue
		}
		tracks, err := h.Queries.ListTracksByArtistIDIncludingFeatured(ctx, localArtist.ID)
		if err != nil {
			return nil, err
		}
		add(tracks)
	}

	rand.Shuffle(len(candidates), func(i, j int) {
		candidates[i], candidates[j] = candidates[j], candidates[i]
	})
	if len(candidates) > count {
		candidates = candidates[:count]
	}
	return candidates, nil
}

func (h *Handler) fallbackSimilarTracks(ctx context.Context, seed songSeed, count int) ([]sqlc.Track, error) {
	return h.Queries.ListRandomTracks(ctx, sqlc.ListRandomTracksParams{
		Limit: int32(count),
		Genre: pgtype.Text{String: seed.genre, Valid: seed.genre != ""},
	})
}

func (h *Handler) GetTopSongsHandler(w http.ResponseWriter, r *http.Request) {
	artistName := strings.TrimSpace(param(r, "artist"))
	if artistName == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: artist")
		return
	}
	user, ok := currentUser(w, r)
	if !ok {
		return
	}
	count := boundedSize(r, "count", 50, maxInfoCount)

	tracks, err := h.topTracks(r.Context(), artistName, count)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	songs, err := h.songEntries(r.Context(), user.ID, tracks)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	encodeResponse(w, r, topSongsSubsonicResponse{
		baseResponse: newBaseResponse(),
		TopSongs:     songListElement{Song: songs},
	})
}

func (h *Handler) topTracks(ctx context.Context, artistName string, count int) ([]sqlc.Track, error) {
	if count <= 0 {
		return nil, nil
	}
	local, err := h.localArtistsByName(ctx)
	if err != nil {
		return nil, err
	}
	artist, ok := local[strings.ToLower(deezer.NormalizeName(artistName))]
	if !ok {
		return nil, nil
	}
	tracks, err := h.Queries.ListTracksByArtistIDIncludingFeatured(ctx, artist.ID)
	if err != nil {
		return nil, err
	}

	if h.externalInfo() {
		deezerArtist, err := h.ensureDeezerArtist(ctx, artist)
		if err != nil {
			slog.Warn("subsonic: top songs Deezer lookup failed", "artist", artist.Name, "error", err)
		} else if deezerArtist != nil {
			top, err := h.Deezer.TopTracks(ctx, deezerArtist.ID, count)
			if err != nil {
				slog.Warn("subsonic: fetching Deezer top tracks failed", "artist", artist.Name, "error", err)
			} else if matched := matchTracksByTitle(top, tracks); len(matched) > 0 {
				if len(matched) > count {
					matched = matched[:count]
				}
				return matched, nil
			}
		}
	}

	sort.SliceStable(tracks, func(i, j int) bool {
		if tracks[i].PlayCount != tracks[j].PlayCount {
			return tracks[i].PlayCount > tracks[j].PlayCount
		}
		return tracks[i].Title < tracks[j].Title
	})
	if len(tracks) > count {
		tracks = tracks[:count]
	}
	return tracks, nil
}

func matchTracksByTitle(deezerTracks []deezer.Track, local []sqlc.Track) []sqlc.Track {
	byTitle := make(map[string][]sqlc.Track, len(local))
	for _, track := range local {
		key := strings.ToLower(deezer.NormalizeName(track.Title))
		byTitle[key] = append(byTitle[key], track)
	}
	matched := make([]sqlc.Track, 0, len(deezerTracks))
	for _, track := range deezerTracks {
		key := strings.ToLower(deezer.NormalizeName(track.Title))
		candidates := byTitle[key]
		if len(candidates) == 0 {
			continue
		}
		matched = append(matched, candidates[0])
		byTitle[key] = candidates[1:]
	}
	return matched
}

func (h *Handler) similarSeed(ctx context.Context, id pgtype.UUID) (songSeed, error) {
	track, err := h.Queries.GetTrack(ctx, id)
	if err == nil {
		artist, err := h.Queries.GetArtist(ctx, track.ArtistID)
		return songSeed{artist: artist, genre: track.Genre}, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return songSeed{}, err
	}

	album, err := h.Queries.GetAlbum(ctx, id)
	if err == nil {
		artist, err := h.Queries.GetArtist(ctx, album.ArtistID)
		if err != nil {
			return songSeed{}, err
		}
		tracks, err := h.Queries.ListTracksByAlbum(ctx, album.ID)
		if err != nil {
			return songSeed{}, err
		}
		return songSeed{artist: artist, genre: firstGenre(tracks)}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return songSeed{}, err
	}

	artist, err := h.Queries.GetArtist(ctx, id)
	if err != nil {
		return songSeed{}, err
	}
	tracks, err := h.Queries.ListTracksByArtistIDIncludingFeatured(ctx, artist.ID)
	if err != nil {
		return songSeed{}, err
	}
	return songSeed{artist: artist, genre: firstGenre(tracks)}, nil
}

func (h *Handler) artistByAnyID(ctx context.Context, id pgtype.UUID) (sqlc.Artist, error) {
	artist, err := h.Queries.GetArtist(ctx, id)
	if err == nil {
		return artist, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return sqlc.Artist{}, err
	}
	album, err := h.Queries.GetAlbum(ctx, id)
	if err == nil {
		return h.Queries.GetArtist(ctx, album.ArtistID)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return sqlc.Artist{}, err
	}
	track, err := h.Queries.GetTrack(ctx, id)
	if err != nil {
		return sqlc.Artist{}, err
	}
	return h.Queries.GetArtist(ctx, track.ArtistID)
}

func (h *Handler) albumByAnyID(ctx context.Context, id pgtype.UUID) (sqlc.Album, error) {
	album, err := h.Queries.GetAlbum(ctx, id)
	if err == nil {
		return album, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return sqlc.Album{}, err
	}
	track, err := h.Queries.GetTrack(ctx, id)
	if err != nil {
		return sqlc.Album{}, err
	}
	return h.Queries.GetAlbum(ctx, track.AlbumID)
}

func (h *Handler) ensureDeezerArtist(ctx context.Context, artist sqlc.Artist) (*deezer.Artist, error) {
	if !h.externalInfo() {
		return nil, nil
	}
	if artist.DeezerID.Valid {
		if artist.ImageUrl != "" {
			return &deezer.Artist{ID: artist.DeezerID.Int64, Name: artist.Name}, nil
		}
		return h.Deezer.Artist(ctx, artist.DeezerID.Int64)
	}

	match, err := h.Deezer.SearchArtist(ctx, artist.Name)
	if err != nil || match == nil {
		return match, err
	}
	if err := h.Queries.SetArtistDeezerID(ctx, sqlc.SetArtistDeezerIDParams{
		ID:       artist.ID,
		DeezerID: pgtype.Int8{Int64: match.ID, Valid: true},
	}); err != nil {
		slog.Warn("subsonic: storing Deezer artist id failed", "artist", artist.Name, "error", err)
	}
	if image := match.LargeImage(); image != "" && artist.ImageUrl == "" {
		if err := h.Queries.SetArtistImage(ctx, sqlc.SetArtistImageParams{
			ID:       artist.ID,
			ImageUrl: image,
		}); err != nil {
			slog.Warn("subsonic: storing Deezer artist image failed", "artist", artist.Name, "error", err)
		}
	}
	return match, nil
}

func (h *Handler) localArtistsByName(ctx context.Context) (map[string]sqlc.Artist, error) {
	artists, err := h.Queries.ListArtists(ctx)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]sqlc.Artist, len(artists))
	for _, artist := range artists {
		key := strings.ToLower(deezer.NormalizeName(artist.Name))
		if _, ok := byName[key]; !ok {
			byName[key] = artist
		}
	}
	return byName, nil
}

func (h *Handler) externalInfo() bool {
	return h.ExternalInfo && h.Deezer != nil
}

func (h *Handler) writeInfoLookupError(w http.ResponseWriter, r *http.Request, err error, notFound string) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, r, rest.CodeDataNotFound, notFound)
	default:
		writeError(w, r, rest.CodeGeneric, "internal error")
	}
}

func firstGenre(tracks []sqlc.Track) string {
	for _, track := range tracks {
		if track.Genre != "" {
			return track.Genre
		}
	}
	return ""
}
