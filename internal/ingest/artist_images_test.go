package ingest

import (
	"context"
	"errors"
	"testing"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

func createArtistWithTrack(t *testing.T, queries *sqlc.Queries, name string) sqlc.Artist {
	t.Helper()
	ctx := context.Background()

	artist, err := queries.CreateArtist(ctx, name)
	if err != nil {
		t.Fatalf("CreateArtist(%q): %v", name, err)
	}
	album, err := queries.CreateAlbum(ctx, sqlc.CreateAlbumParams{
		Title:    name + " Album",
		ArtistID: artist.ID,
	})
	if err != nil {
		t.Fatalf("CreateAlbum: %v", err)
	}
	track, err := queries.CreateTrack(ctx, sqlc.CreateTrackParams{
		Title:    "Track",
		AlbumID:  album.ID,
		ArtistID: artist.ID,
		Path:     "/music/" + name + ".flac",
	})
	if err != nil {
		t.Fatalf("CreateTrack: %v", err)
	}
	if err := queries.CreateTrackArtist(ctx, sqlc.CreateTrackArtistParams{
		TrackID:  track.ID,
		ArtistID: artist.ID,
	}); err != nil {
		t.Fatalf("CreateTrackArtist: %v", err)
	}

	return artist
}

func TestBackfillArtistImages_FetchesRealTrackArtistsOnly(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()

	trackArtist := createArtistWithTrack(t, queries, "Radiohead")
	composite, err := queries.CreateArtist(ctx, "Various Artists")
	if err != nil {
		t.Fatalf("CreateArtist: %v", err)
	}

	var fetched []string
	fetcher := ArtistImageFetcher(func(_ context.Context, name string, _ []string) (ArtistImage, error) {
		fetched = append(fetched, name)
		return ArtistImage{URL: "https://cdn-images.dzcdn.net/images/artist/96b688020014a21cb80a0268b90287f5/1000x1000-000000-80-0-0.jpg", DeezerID: 399}, nil
	})

	if err := BackfillArtistImages(ctx, queries, fetcher, 10, 0); err != nil {
		t.Fatalf("BackfillArtistImages: %v", err)
	}

	if len(fetched) != 1 || fetched[0] != "Radiohead" {
		t.Errorf("fetched artists = %v, want only [Radiohead]", fetched)
	}

	got, err := queries.GetArtist(ctx, trackArtist.ID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if got.ImageUrl == "" {
		t.Error("track artist image_url was not stored")
	}
	if !got.DeezerID.Valid || got.DeezerID.Int64 != 399 {
		t.Errorf("DeezerID = %#v, want 399", got.DeezerID)
	}
	if !got.ImageCheckedAt.Valid {
		t.Error("track artist image_checked_at was not set")
	}

	compositeAfter, err := queries.GetArtist(ctx, composite.ID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if compositeAfter.ImageUrl != "" || compositeAfter.ImageCheckedAt.Valid {
		t.Error("composite album artist must not be looked up")
	}

	fetched = nil
	if err := BackfillArtistImages(ctx, queries, fetcher, 10, 0); err != nil {
		t.Fatalf("second BackfillArtistImages: %v", err)
	}
	if len(fetched) != 0 {
		t.Errorf("fetched artists on second pass = %v, want none", fetched)
	}
}

func TestBackfillArtistImages_RecordsConfirmedMissAsChecked(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()

	artist := createArtistWithTrack(t, queries, "Unknown Artist")

	var calls int
	fetcher := ArtistImageFetcher(func(_ context.Context, _ string, _ []string) (ArtistImage, error) {
		calls++
		return ArtistImage{}, nil
	})

	if err := BackfillArtistImages(ctx, queries, fetcher, 10, 0); err != nil {
		t.Fatalf("BackfillArtistImages: %v", err)
	}
	if err := BackfillArtistImages(ctx, queries, fetcher, 10, 0); err != nil {
		t.Fatalf("second BackfillArtistImages: %v", err)
	}

	if calls != 1 {
		t.Errorf("fetcher called %d times, want 1", calls)
	}

	got, err := queries.GetArtist(ctx, artist.ID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if got.ImageUrl != "" {
		t.Errorf("image_url = %q, want empty", got.ImageUrl)
	}
	if !got.ImageCheckedAt.Valid {
		t.Error("a confirmed miss must set image_checked_at")
	}
}

func TestBackfillArtistImages_LookupErrorIsRetried(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()

	artist := createArtistWithTrack(t, queries, "Radiohead")

	failing := ArtistImageFetcher(func(_ context.Context, _ string, _ []string) (ArtistImage, error) {
		return ArtistImage{}, errors.New("quota limit exceeded")
	})
	if err := BackfillArtistImages(ctx, queries, failing, 10, 0); err != nil {
		t.Fatalf("BackfillArtistImages with a failing fetcher: %v", err)
	}

	got, err := queries.GetArtist(ctx, artist.ID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if got.ImageCheckedAt.Valid {
		t.Fatal("image_checked_at must stay NULL after a failed lookup")
	}

	succeeding := ArtistImageFetcher(func(_ context.Context, _ string, _ []string) (ArtistImage, error) {
		return ArtistImage{URL: "https://cdn-images.dzcdn.net/images/artist/96b688020014a21cb80a0268b90287f5/1000x1000-000000-80-0-0.jpg", DeezerID: 399}, nil
	})
	if err := BackfillArtistImages(ctx, queries, succeeding, 10, 0); err != nil {
		t.Fatalf("second BackfillArtistImages: %v", err)
	}

	got, err = queries.GetArtist(ctx, artist.ID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if got.ImageUrl == "" {
		t.Error("artist was not retried after a failed lookup")
	}
	if !got.ImageCheckedAt.Valid {
		t.Error("image_checked_at was not set after the retry succeeded")
	}
}

func TestBackfillArtistImages_ContinuesPastFailedArtist(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()

	failed := createArtistWithTrack(t, queries, "A Artist")
	succeeded := createArtistWithTrack(t, queries, "B Artist")

	calls := 0
	fetcher := ArtistImageFetcher(func(_ context.Context, name string, _ []string) (ArtistImage, error) {
		calls++
		if calls > 5 {
			return ArtistImage{}, errors.New("fetcher called too many times")
		}
		if name == "A Artist" {
			return ArtistImage{}, errors.New("artist not found")
		}
		return ArtistImage{URL: "https://cdn-images.dzcdn.net/images/artist/96b688020014a21cb80a0268b90287f5/1000x1000-000000-80-0-0.jpg", DeezerID: 399}, nil
	})

	if err := BackfillArtistImages(ctx, queries, fetcher, 1, 0); err != nil {
		t.Fatalf("BackfillArtistImages: %v", err)
	}

	got, err := queries.GetArtist(ctx, succeeded.ID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if got.ImageUrl == "" {
		t.Error("a failed lookup must not prevent later artists from getting a photo")
	}
	if !got.ImageCheckedAt.Valid {
		t.Error("image_checked_at was not set for a successful lookup")
	}

	got, err = queries.GetArtist(ctx, failed.ID)
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if got.ImageCheckedAt.Valid {
		t.Error("a failed lookup must leave image_checked_at NULL")
	}
}

func TestBackfillArtistImages_AbortsAfterConsecutiveFailures(t *testing.T) {
	queries := testQueries(t)
	ctx := context.Background()

	for _, name := range []string{"Artist A", "Artist B", "Artist C", "Artist D", "Artist E"} {
		createArtistWithTrack(t, queries, name)
	}

	calls := 0
	fetcher := ArtistImageFetcher(func(_ context.Context, _ string, _ []string) (ArtistImage, error) {
		calls++
		return ArtistImage{}, errors.New("deezer unavailable")
	})

	if err := BackfillArtistImages(ctx, queries, fetcher, 10, 0); err != nil {
		t.Fatalf("BackfillArtistImages: %v", err)
	}
	if calls != artistImageMaxConsecutiveFailures {
		t.Errorf("fetcher called %d times, want %d before aborting the pass", calls, artistImageMaxConsecutiveFailures)
	}

	artists, err := queries.ListArtists(ctx)
	if err != nil {
		t.Fatalf("ListArtists: %v", err)
	}
	for _, artist := range artists {
		if artist.ImageCheckedAt.Valid {
			t.Errorf("artist %q was marked as checked despite a failing lookup", artist.Name)
		}
	}
}

func TestBackfillArtistImages_PassesTheArtistsAlbumTitles(t *testing.T) {
	queries := testQueries(t)
	createArtistWithTrack(t, queries, "BAILEY")

	var got []string
	fetcher := ArtistImageFetcher(func(_ context.Context, _ string, albumTitles []string) (ArtistImage, error) {
		got = albumTitles
		return ArtistImage{}, nil
	})
	if err := BackfillArtistImages(t.Context(), queries, fetcher, 10, 0); err != nil {
		t.Fatalf("BackfillArtistImages: %v", err)
	}

	if len(got) != 1 || got[0] != "BAILEY Album" {
		t.Errorf("album titles = %v, want [BAILEY Album]", got)
	}
}
