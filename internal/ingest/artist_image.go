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

// ArtistImageFetcher looks up an artist photo and its Deezer ID. albumTitles
// are some of the artist's albums, used to tell apart artists sharing a name.
// A nil fetcher disables lookups.
type ArtistImageFetcher func(ctx context.Context, artistName string, albumTitles []string) (ArtistImage, error)

// NewDeezerArtistImageFetcher queries Deezer's public search, which needs no
// API key. iTunes Search, also used for album cover art, has no equivalent:
// its musicArtist entity returns no artwork field at all.
func NewDeezerArtistImageFetcher(client *deezer.Client) ArtistImageFetcher {
	return func(ctx context.Context, artistName string, albumTitles []string) (ArtistImage, error) {
		// Several Deezer artists can share a name, and a name search returns
		// whichever ranks first. An album credited to the same name pins down
		// the right one.
		for _, title := range albumTitles {
			album, err := client.SearchAlbum(ctx, artistName, title)
			if err != nil {
				return ArtistImage{}, err
			}
			if album != nil && album.Artist.ID != 0 {
				return ArtistImage{URL: album.Artist.LargeImage(), DeezerID: album.Artist.ID}, nil
			}
		}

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
