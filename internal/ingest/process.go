package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

// incompleteModTime marks a track whose ingest has not finished. No real file
// has this mtime, so the next scan always retries it.
const incompleteModTime = math.MinInt64

func ProcessFile(ctx context.Context, path string, queries *sqlc.Queries, coverArtDir string) error {
	// Stat before probing so a write that lands during ingest leaves a newer
	// mtime/size on disk for the next scan to pick up.
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("ingest: statting %s: %w", path, err)
	}
	modTime := info.ModTime().UnixNano()
	sizeBytes := info.Size()

	var existingTrack *sqlc.Track
	prevTrack, err := queries.GetTrackByPath(ctx, path)
	if err == nil {
		existingTrack = &prevTrack
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("ingest: looking up track %s: %w", path, err)
	}

	// A scan that starts while a file is still being ingested queues it again,
	// so by now this version may already be stored.
	if existingTrack != nil && existingTrack.FileModTime.Valid &&
		existingTrack.FileModTime.Int64 == modTime && existingTrack.SizeBytes == sizeBytes {
		return nil
	}

	output, err := probeFile(path)
	if err != nil {
		return fmt.Errorf("ingest: processing %s: %w", path, err)
	}

	track, err := trackFromProbe(path, output)
	if err != nil {
		if errors.Is(err, ErrVideoFile) {
			if albumID, delErr := queries.DeleteTrackByPath(ctx, path); delErr == nil {
				if cleanErr := queries.DeleteAlbumsWithoutTracks(ctx, []pgtype.UUID{albumID}); cleanErr != nil {
					return fmt.Errorf("ingest: removing empty album after video rejection of %s: %w", path, cleanErr)
				}
			} else if !errors.Is(delErr, pgx.ErrNoRows) {
				return fmt.Errorf("ingest: deleting video track row %s: %w", path, delErr)
			}
			return &VideoFileError{Path: path, ModTime: modTime, Size: sizeBytes}
		}
		return fmt.Errorf("ingest: normalizing %s: %w", path, err)
	}
	track.SizeBytes = sizeBytes

	artistName := output.Format.Tags["artist"]
	if artistName == "" {
		return fmt.Errorf("ingest: %s missing artist tag", path)
	}

	artistNames := SplitArtistNames(artistName)

	var trackArtists []sqlc.Artist
	linked := make(map[string]bool, len(artistNames))
	for _, name := range artistNames {
		if linked[name] {
			continue
		}
		linked[name] = true
		trackArtist, err := queries.GetArtistByName(ctx, name)
		if err != nil {
			trackArtist, err = queries.CreateArtist(ctx, name)
			if err != nil {
				return fmt.Errorf("ingest: creating artist %q: %w", name, err)
			}
		}
		trackArtists = append(trackArtists, trackArtist)
	}
	if len(trackArtists) == 0 {
		return fmt.Errorf("ingest: %s has no usable name in artist tag %q", path, artistName)
	}

	albumArtistTag := output.Format.Tags["album_artist"]
	albumArtistName := effectiveAlbumArtist(output.Format.Tags)

	albumArtist, err := queries.GetArtistByName(ctx, albumArtistName)
	if err != nil {
		albumArtist, err = queries.CreateArtist(ctx, albumArtistName)
		if err != nil {
			return fmt.Errorf("ingest: creating album artist %q: %w", albumArtistName, err)
		}
	}

	albumTitle := output.Format.Tags["album"]
	if albumTitle == "" {
		return fmt.Errorf("ingest: %s missing album tag", path)
	}

	dateTag := output.Format.Tags["date"]
	var releaseYear pgtype.Int4
	if len(dateTag) >= 4 {
		if year, err := strconv.Atoi(dateTag[:4]); err == nil {
			releaseYear = pgtype.Int4{Int32: int32(year), Valid: true}
		}
	}

	album, err := queries.GetAlbumByTitleAndArtist(ctx, sqlc.GetAlbumByTitleAndArtistParams{
		Title:    albumTitle,
		ArtistID: albumArtist.ID,
	})
	// Without an album_artist tag, a track with a different artist (e.g. a
	// feat.) would fork a second album with the same title. Sibling files in
	// the same directory with the same album title and year are treated as
	// one album. Some taggers copy each track's artist into album_artist,
	// which carries no album-level information, so it is treated as missing.
	noAlbumArtist := albumArtistTag == "" || albumArtistTag == artistName
	if err != nil && noAlbumArtist {
		album, err = queries.GetAlbumByTitleInDirectory(ctx, sqlc.GetAlbumByTitleInDirectoryParams{
			Title:       albumTitle,
			Dir:         filepath.Dir(path),
			ReleaseYear: releaseYear,
		})
	}
	// Keep the track's current album if its title matches so correcting the
	// year on a various-artists folder updates the album instead of splitting it.
	if err != nil && noAlbumArtist && existingTrack != nil {
		if prevAlbum, prevErr := queries.GetAlbum(ctx, existingTrack.AlbumID); prevErr == nil && prevAlbum.Title == albumTitle {
			album = prevAlbum
			err = nil
		}
	}
	if err != nil {
		album, err = queries.CreateAlbum(ctx, sqlc.CreateAlbumParams{
			Title:        albumTitle,
			ArtistID:     albumArtist.ID,
			ReleaseYear:  releaseYear,
			CoverArtPath: "",
		})
		if err != nil {
			return fmt.Errorf("ingest: creating album %q: %w", albumTitle, err)
		}
	} else if existingTrack != nil && releaseYear.Valid && (!album.ReleaseYear.Valid || album.ReleaseYear.Int32 != releaseYear.Int32) {
		if err := queries.UpdateAlbumReleaseYear(ctx, sqlc.UpdateAlbumReleaseYearParams{
			ID:          album.ID,
			ReleaseYear: releaseYear,
		}); err != nil {
			return fmt.Errorf("ingest: updating release year of album %q: %w", albumTitle, err)
		}
		album.ReleaseYear = releaseYear
	}

	var bitDepth, sampleRate, channels int32
	for _, s := range output.Streams {
		if s.CodecType == "audio" {
			bd, _ := strconv.Atoi(s.BitsPerRawSample)
			sr, _ := strconv.Atoi(s.SampleRate)
			bitDepth = int32(bd)
			sampleRate = int32(sr)
			channels = int32(s.Channels)
			break
		}
	}

	var replayGainDB pgtype.Float8
	if lufs, err := measureLoudness(path, int(sampleRate)); err == nil {
		if gain, err := replayGainFromLoudness(lufs); err == nil {
			replayGainDB = pgtype.Float8{Float64: gain, Valid: true}
		}
	}

	// An imported song keeps the id clients saw in search results and can
	// supply cover art when the audio container carries none (such as Opus).
	var importedID pgtype.UUID
	var externalCoverURL string
	if imported, err := queries.GetExternalSongByPath(ctx, path); err == nil {
		if existingTrack == nil {
			importedID = imported.ID
		}
		externalCoverURL = imported.CoverUrl
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("ingest: looking up imported song %s: %w", path, err)
	}

	coverPath := filepath.Join(coverArtDir, album.ID.String()+".jpg")
	if err := extractCoverArt(path, coverPath); err != nil {
		// The album already has a cover from an earlier track; searching
		// again for every track only repeats the same lookups.
		if album.CoverArtPath == "" {
			if externalCoverURL != "" && DownloadCoverArt(ctx, externalCoverURL, coverPath) == nil {
				if err := queries.UpdateAlbumCoverArt(ctx, sqlc.UpdateAlbumCoverArtParams{
					ID:           album.ID,
					CoverArtPath: coverPath,
				}); err != nil {
					slog.Error("ingest: saving cover art path failed", "error", err)
				}
			} else {
				fetchFallbackCover(ctx, queries, album.ID, albumArtistName, albumTitle, coverPath)
			}
		}
	} else if err := queries.UpdateAlbumCoverArt(ctx, sqlc.UpdateAlbumCoverArtParams{
		ID:           album.ID,
		CoverArtPath: coverPath,
	}); err != nil {
		slog.Error("ingest: saving cover art path failed", "error", err)
	}

	fingerprint, err := FingerprintFile(path)
	if err != nil {
		slog.Warn("ingest: fingerprinting failed", "path", path, "error", err)
		fingerprint = ""
	} else if fingerprint != "" {
		if existing, err := queries.GetTrackByFingerprint(ctx, sqlc.GetTrackByFingerprintParams{
			Fingerprint: fingerprint,
			ExcludePath: path,
		}); err == nil {
			slog.Warn("ingest: possible duplicate track detected", "path", path, "duplicated_of", existing.Path)
		}
	}

	upsertedTrack, err := queries.UpsertTrack(ctx, sqlc.UpsertTrackParams{
		Title:             track.Title,
		AlbumID:           album.ID,
		ArtistID:          trackArtists[0].ID,
		Genre:             track.Genre,
		TrackNumber:       int32(track.TrackNumber),
		DiscNumber:        int32(track.DiscNumber),
		DurationSeconds:   int32(track.DurationSeconds),
		Path:              path,
		Format:            track.Format,
		ReplayGainTrackDb: replayGainDB,
		BitDepth:          bitDepth,
		SampleRate:        sampleRate,
		Channels:          channels,
		BitRate:           int32(track.BitRate),
		SizeBytes:         track.SizeBytes,
		Fingerprint:       fingerprint,
		FileModTime:       pgtype.Int8{Int64: incompleteModTime, Valid: true},
		ID:                importedID,
	})

	if err != nil {
		return fmt.Errorf("ingest: upserting track %s: %w", path, err)
	}

	if err := queries.DeleteTrackArtistsByTrack(ctx, upsertedTrack.ID); err != nil {
		return fmt.Errorf("ingest: clearing artists for track %s: %w", path, err)
	}

	for i, a := range trackArtists {
		if err := queries.CreateTrackArtist(ctx, sqlc.CreateTrackArtistParams{
			TrackID:  upsertedTrack.ID,
			ArtistID: a.ID,
			Position: int32(i),
		}); err != nil {
			return fmt.Errorf("ingest: linking artist %q to track %s: %w", a.Name, path, err)
		}
	}

	if album.ArtistID != albumArtist.ID {
		if err := queries.SetAlbumArtistToMostFrequent(ctx, album.ID); err != nil {
			return fmt.Errorf("ingest: updating artist of album %q: %w", albumTitle, err)
		}
	}

	if existingTrack != nil && existingTrack.FileModTime.Valid && existingTrack.FileModTime.Int64 == incompleteModTime {
		// The interrupted attempt may already have moved the track, so the
		// album it left behind is no longer known.
		if err := queries.DeleteAllAlbumsWithoutTracks(ctx); err != nil {
			return fmt.Errorf("ingest: removing empty albums: %w", err)
		}
	} else if existingTrack != nil && existingTrack.AlbumID != album.ID {
		if err := queries.DeleteAlbumsWithoutTracks(ctx, []pgtype.UUID{existingTrack.AlbumID}); err != nil {
			return fmt.Errorf("ingest: removing empty album: %w", err)
		}
		if err := refreshAlbumArtist(ctx, queries, existingTrack.AlbumID); err != nil {
			return fmt.Errorf("ingest: refreshing artist of previous album: %w", err)
		}
	}

	// Write the real mtime only after every step succeeded so a failure
	// leaves incompleteModTime behind and the next scan retries the file.
	if err := queries.SetTrackFileModTime(ctx, sqlc.SetTrackFileModTimeParams{
		Path:        path,
		FileModTime: pgtype.Int8{Int64: modTime, Valid: true},
	}); err != nil {
		return fmt.Errorf("ingest: recording mod time for %s: %w", path, err)
	}

	return nil
}

func effectiveAlbumArtist(tags map[string]string) string {
	if aa := tags["album_artist"]; aa != "" {
		return aa
	}
	return tags["artist"]
}

func refreshAlbumArtist(ctx context.Context, queries *sqlc.Queries, albumID pgtype.UUID) error {
	album, err := queries.GetAlbum(ctx, albumID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("looking up album: %w", err)
	}

	tracks, err := queries.ListTracksByAlbum(ctx, albumID)
	if err != nil {
		return fmt.Errorf("listing tracks: %w", err)
	}
	if len(tracks) == 0 {
		return nil
	}
	for _, tr := range tracks {
		if tr.ArtistID == album.ArtistID {
			return nil
		}
	}

	albumArtist, err := queries.GetArtist(ctx, album.ArtistID)
	if err != nil {
		return fmt.Errorf("looking up album artist: %w", err)
	}
	names := make(map[string]bool)
	explicit := false
	for _, tr := range tracks {
		// A file changed since its last ingest no longer matches its stored
		// track. Its own re-ingest settles this album again.
		info, err := os.Stat(tr.Path)
		if err != nil || info.Size() != tr.SizeBytes ||
			(tr.FileModTime.Valid && info.ModTime().UnixNano() != tr.FileModTime.Int64) {
			return nil
		}
		output, err := probeFile(tr.Path)
		if err != nil {
			// Can't tell whether the album artist still comes from this file.
			return nil
		}
		tags := output.Format.Tags
		name := effectiveAlbumArtist(tags)
		if name == "" || name == albumArtist.Name {
			return nil
		}
		names[name] = true
		explicit = explicit || name != tags["artist"]
	}

	var artistID pgtype.UUID
	if len(names) == 1 {
		for name := range names {
			artist, err := queries.GetArtistByName(ctx, name)
			if errors.Is(err, pgx.ErrNoRows) {
				// The file was retagged after the check above.
				return nil
			}
			if err != nil {
				return fmt.Errorf("looking up artist %q: %w", name, err)
			}
			artistID = artist.ID
		}
	} else if explicit {
		// Conflicting album_artist tags give no better answer than the current one.
		return nil
	} else {
		artistID, err = queries.GetMostFrequentAlbumTrackArtist(ctx, albumID)
		if err != nil {
			return fmt.Errorf("looking up most frequent artist: %w", err)
		}
	}

	// Ingest looks albums up by title and artist, so a second album with the
	// same pair would be ambiguous; join the existing one instead.
	same, err := queries.GetAlbumByTitleAndArtist(ctx, sqlc.GetAlbumByTitleAndArtistParams{Title: album.Title, ArtistID: artistID})
	if errors.Is(err, pgx.ErrNoRows) {
		if err := queries.UpdateAlbumArtist(ctx, sqlc.UpdateAlbumArtistParams{ID: albumID, ArtistID: artistID}); err != nil {
			return fmt.Errorf("setting album artist: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("looking up album with the same title and artist: %w", err)
	}
	if err := queries.MoveAlbumContents(ctx, sqlc.MoveAlbumContentsParams{FromAlbumID: albumID, ToAlbumID: same.ID}); err != nil {
		return fmt.Errorf("merging into album with the same title and artist: %w", err)
	}
	if err := queries.DeleteAlbumsWithoutTracks(ctx, []pgtype.UUID{albumID}); err != nil {
		return fmt.Errorf("removing merged album: %w", err)
	}
	return nil
}

func fetchFallbackCover(ctx context.Context, queries *sqlc.Queries, albumID pgtype.UUID, artist, title, coverPath string) {
	coverURL, err := FetchCoverArtURL(ctx, artist, title)
	if err != nil {
		slog.Warn("ingest: searching fallback cover art failed", "album", title, "error", err)
	}
	if coverURL == "" {
		slog.Info("ingest: no matching fallback cover art", "artist", artist, "album", title)
		return
	}
	if err := DownloadCoverArt(ctx, coverURL, coverPath); err != nil {
		slog.Error("ingest: downloading fallback cover art failed", "error", err)
		return
	}
	if err := queries.UpdateAlbumCoverArt(ctx, sqlc.UpdateAlbumCoverArtParams{
		ID:           albumID,
		CoverArtPath: coverPath,
	}); err != nil {
		slog.Error("ingest: saving fallback cover art path failed", "error", err)
	}
}
