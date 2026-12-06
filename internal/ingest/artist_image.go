package ingest

import (
	"context"

	"github.com/raloonsoc/sonora/internal/deezer"
)

// ArtistImage is the result of an artist lookup. URL is empty when Deezer has
// no real photo; DeezerID is zero when there was no exact name match.
type ArtistImage struct {
	URL      string
	DeezerID int64
}

// ArtistImageFetcher looks up an artist photo and its Deezer ID. A nil
// fetcher disables lookups.
type ArtistImageFetcher func(ctx context.Context, artistName string) (ArtistImage, error)

// NewDeezerArtistImageFetcher queries Deezer's public artist search, which
// needs no API key. iTunes Search, already used for album cover art, has no
// equivalent: its musicArtist entity returns no artwork field at all.
func NewDeezerArtistImageFetcher(client *deezer.Client) ArtistImageFetcher {
	return func(ctx context.Context, artistName string) (ArtistImage, error) {
		artist, err := client.SearchArtist(ctx, artistName)
		if err != nil || artist == nil {
			return ArtistImage{}, err
		}
		return ArtistImage{
			URL:      artist.LargeImage(),
			DeezerID: artist.ID,
		}, nil
	}
}
