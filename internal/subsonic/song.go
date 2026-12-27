package subsonic

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/streaming"
)

// entryAnnotations holds the per-user state attached to an entry. Keeping it
// separate means adding a field such as userRating is a one-line change.
type entryAnnotations struct {
	Starred    *time.Time
	UserRating int
}

// newSongEntry is the single place track rows become OpenSubsonic child
// entries, so every endpoint exposes the same fields. album and artist are
// optional context for callers that only have the track row.
func newSongEntry(track sqlc.Track, album sqlc.Album, artist sqlc.Artist, artistRefs []artistID3Ref, displayArtist string, annotations entryAnnotations) songEntry {
	suffix, contentType := streaming.TrackSuffixAndContentType(track.Format, track.Path)
	entry := songEntry{
		ID:           track.ID.String(),
		Title:        track.Title,
		IsDir:        false,
		Type:         "music",
		Track:        int(track.TrackNumber),
		Duration:     int(track.DurationSeconds),
		Suffix:       suffix,
		ContentType:  contentType,
		Genre:        track.Genre,
		DiscNumber:   int(track.DiscNumber),
		BitDepth:     int(track.BitDepth),
		SamplingRate: int(track.SampleRate),
		ChannelCount: int(track.Channels),
		Path:         track.Path,
		// Truncate bps→kbps to match internal/streaming's maxBitRate comparison.
		BitRate:       int(track.BitRate) / 1000,
		Size:          int(track.SizeBytes),
		Artists:       artistRefs,
		DisplayArtist: displayArtist,
		Starred:       annotations.Starred,
		UserRating:    annotations.UserRating,
	}
	if track.ReplayGainTrackDb.Valid && !math.IsNaN(track.ReplayGainTrackDb.Float64) && !math.IsInf(track.ReplayGainTrackDb.Float64, 0) {
		gain := track.ReplayGainTrackDb.Float64
		entry.ReplayGain = &replayGainEntry{TrackGain: &gain}
	}
	if album.ID.Valid {
		entry.Parent = album.ID.String()
		entry.Album = album.Title
		entry.AlbumID = album.ID.String()
		entry.CoverArt = album.ID.String()
		if album.ReleaseYear.Valid {
			entry.Year = int(album.ReleaseYear.Int32)
		}
	}
	if artist.ID.Valid {
		entry.Artist = artist.Name
		entry.ArtistID = artist.ID.String()
	}
	return entry
}

// songEntries builds entries for a batch of tracks with a fixed number of
// queries: albums, artists, linked artists, starred tracks and ratings are
// each loaded once for the whole batch.
func (h *Handler) songEntries(ctx context.Context, userID pgtype.UUID, tracks []sqlc.Track) ([]songEntry, error) {
	if len(tracks) == 0 {
		return []songEntry{}, nil
	}

	albumIDs := make([]pgtype.UUID, 0, len(tracks))
	artistIDs := make([]pgtype.UUID, 0, len(tracks))
	trackIDs := make([]pgtype.UUID, 0, len(tracks))
	seenAlbums := make(map[string]bool, len(tracks))
	seenArtists := make(map[string]bool, len(tracks))
	for _, track := range tracks {
		trackIDs = append(trackIDs, track.ID)
		if key := track.AlbumID.String(); !seenAlbums[key] {
			seenAlbums[key] = true
			albumIDs = append(albumIDs, track.AlbumID)
		}
		if key := track.ArtistID.String(); !seenArtists[key] {
			seenArtists[key] = true
			artistIDs = append(artistIDs, track.ArtistID)
		}
	}

	albumsByID, err := h.albumsByIDs(ctx, albumIDs)
	if err != nil {
		return nil, err
	}
	artistsByID, err := h.artistsByIDs(ctx, artistIDs)
	if err != nil {
		return nil, err
	}
	linkedArtists, err := h.Queries.ListArtistsByTrackIDs(ctx, trackIDs)
	if err != nil {
		return nil, err
	}
	starred, err := h.starredItemTimes(ctx, userID, "track")
	if err != nil {
		return nil, err
	}
	ratings, err := h.ratingsByType(ctx, userID, "track")
	if err != nil {
		return nil, err
	}

	refsByTrack := make(map[string][]artistID3Ref, len(tracks))
	for _, row := range linkedArtists {
		key := row.TrackID.String()
		refsByTrack[key] = append(refsByTrack[key], artistID3Ref{ID: row.ID.String(), Name: row.Name})
	}

	entries := make([]songEntry, 0, len(tracks))
	for _, track := range tracks {
		key := track.ID.String()
		refs := refsByTrack[key]
		entries = append(entries, newSongEntry(
			track,
			albumsByID[track.AlbumID.String()],
			artistsByID[track.ArtistID.String()],
			refs,
			displayArtist(refs),
			entryAnnotations{
				Starred:    starredAt(starred, key),
				UserRating: ratingFor(ratings, key),
			},
		))
	}
	return entries, nil
}

// tracksByIDs loads tracks and returns them in the requested order, skipping
// ids that no longer exist.
func (h *Handler) tracksByIDs(ctx context.Context, ids []pgtype.UUID) ([]sqlc.Track, error) {
	if len(ids) == 0 {
		return []sqlc.Track{}, nil
	}
	rows, err := h.Queries.ListTracksByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]sqlc.Track, len(rows))
	for _, track := range rows {
		byID[track.ID.String()] = track
	}
	tracks := make([]sqlc.Track, 0, len(ids))
	for _, id := range ids {
		if track, ok := byID[id.String()]; ok {
			tracks = append(tracks, track)
		}
	}
	return tracks, nil
}

func (h *Handler) albumsByIDs(ctx context.Context, ids []pgtype.UUID) (map[string]sqlc.Album, error) {
	byID := make(map[string]sqlc.Album, len(ids))
	if len(ids) == 0 {
		return byID, nil
	}
	rows, err := h.Queries.ListAlbumsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, album := range rows {
		byID[album.ID.String()] = album
	}
	return byID, nil
}

func (h *Handler) artistsByIDs(ctx context.Context, ids []pgtype.UUID) (map[string]sqlc.Artist, error) {
	byID := make(map[string]sqlc.Artist, len(ids))
	if len(ids) == 0 {
		return byID, nil
	}
	rows, err := h.Queries.ListArtistsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, artist := range rows {
		byID[artist.ID.String()] = artist
	}
	return byID, nil
}

func displayArtist(refs []artistID3Ref) string {
	names := make([]string, 0, len(refs))
	for _, ref := range refs {
		names = append(names, ref.Name)
	}
	return strings.Join(names, " & ")
}
