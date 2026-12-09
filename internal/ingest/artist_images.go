package ingest

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

const (
	ArtistImageBackfillBatchSize int32 = 50
	ArtistImageBackfillDelay           = time.Second

	artistImageMaxConsecutiveFailures = 3
	artistImageAlbumHints             = 3
)

// BackfillArtistImages looks up photos for artists that no lookup has
// covered yet. Only real track artists are queried: composite album_artist
// rows exist solely for album grouping. The pass walks artists by
// (name, id) keyset cursor, so an artist whose lookup fails is skipped for
// the rest of the pass instead of blocking the ones after it; a run aborts
// after a few consecutive failures, which points at an outage or quota
// error rather than one bad name. Skipped artists keep image_checked_at
// NULL and are retried on the next pass.
func BackfillArtistImages(ctx context.Context, queries *sqlc.Queries, fetcher ArtistImageFetcher, batchSize int32, delay time.Duration) error {
	if fetcher == nil {
		return nil
	}

	var afterName pgtype.Text
	var afterID pgtype.UUID
	consecutiveFailures := 0

	for {
		artists, err := queries.ListArtistsNeedingImage(ctx, sqlc.ListArtistsNeedingImageParams{
			AfterName: afterName,
			AfterID:   afterID,
			PageSize:  batchSize,
		})
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("ingest: listing artists needing an image: %w", err)
		}
		if len(artists) == 0 {
			return nil
		}

		for _, artist := range artists {
			afterName = pgtype.Text{String: artist.Name, Valid: true}
			afterID = artist.ID

			albumTitles, err := queries.ListAlbumTitlesByTrackArtist(ctx, sqlc.ListAlbumTitlesByTrackArtistParams{
				ArtistID: artist.ID,
				RowLimit: artistImageAlbumHints,
			})
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("ingest: listing albums of artist %q: %w", artist.Name, err)
			}

			image, fetchErr := fetcher(ctx, artist.Name, albumTitles)
			if fetchErr != nil {
				if ctx.Err() != nil {
					return nil
				}
				consecutiveFailures++
				slog.Warn("ingest: artist image lookup failed", "artist", artist.Name, "error", fetchErr)
				if consecutiveFailures >= artistImageMaxConsecutiveFailures {
					return nil
				}
			} else {
				consecutiveFailures = 0
				// Store the Deezer ID before image_checked_at is set: a
				// failure between the two updates must be retried.
				if image.DeezerID != 0 {
					if err := queries.SetArtistDeezerID(ctx, sqlc.SetArtistDeezerIDParams{
						ID:       artist.ID,
						DeezerID: pgtype.Int8{Int64: image.DeezerID, Valid: true},
					}); err != nil {
						if ctx.Err() != nil {
							return nil
						}
						return fmt.Errorf("ingest: saving Deezer ID for artist %q: %w", artist.Name, err)
					}
				}
				if err := queries.SetArtistImage(ctx, sqlc.SetArtistImageParams{
					ID:       artist.ID,
					ImageUrl: image.URL,
				}); err != nil {
					if ctx.Err() != nil {
						return nil
					}
					return fmt.Errorf("ingest: saving image for artist %q: %w", artist.Name, err)
				}
			}

			if !sleepContext(ctx, delay) {
				return nil
			}
		}
	}
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
