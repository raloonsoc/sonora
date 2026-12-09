package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/raloonsoc/sonora/internal/deezer"
)

const (
	coverSearchLimit   = 25
	coverSearchTimeout = 10 * time.Second
	itunesArtworkSmall = "100x100bb"
	itunesArtworkLarge = "600x600bb"
)

var (
	itunesSearchURL = "https://itunes.apple.com/search"
	coverHTTPClient = &http.Client{Timeout: coverSearchTimeout}
	coverDeezer     = deezer.NewClient(coverHTTPClient)

	// Stores append the release type to singles and EPs ("X - Single"),
	// which file tags don't carry.
	releaseTypeSuffix = regexp.MustCompile(`(?i)\s+-\s+(single|ep)$`)
)

type coverCandidate struct {
	artist string
	title  string
	url    string
}

// FetchCoverArtURL searches iTunes, then Deezer, for an album cover. Search
// results are fuzzy and their first hit is often another album, so a result
// is only accepted when its title matches and either its artist matches or
// it is the only artist with an album of that exact title. It returns "" when
// nothing matches clearly: no cover is better than another album's cover.
func FetchCoverArtURL(ctx context.Context, artist, album string) (string, error) {
	searches := []func() ([]coverCandidate, error){
		func() ([]coverCandidate, error) { return searchITunesAlbums(ctx, artist+" "+album) },
		func() ([]coverCandidate, error) { return searchDeezerAlbums(ctx, artist+" "+album) },
		// Catalogs may credit the artist under another name (e.g. a
		// romanized one), which the artist+title searches can miss.
		func() ([]coverCandidate, error) { return searchITunesAlbums(ctx, album) },
		func() ([]coverCandidate, error) { return searchDeezerAlbums(ctx, album) },
	}

	var candidates []coverCandidate
	var errs []error
	for _, search := range searches {
		found, err := search()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		candidates = append(candidates, found...)
		if cover := matchCoverByArtist(candidates, artist, album); cover != "" {
			return cover, nil
		}
	}
	if cover := matchCoverByUniqueTitle(candidates, album); cover != "" {
		return cover, nil
	}
	return "", errors.Join(errs...)
}

func matchCoverByArtist(candidates []coverCandidate, artist, album string) string {
	wanted := map[string]bool{matchKey(artist): true}
	for _, name := range SplitArtistNames(artist) {
		wanted[matchKey(name)] = true
	}

	for _, c := range candidates {
		if !titlesMatch(c.title, album) {
			continue
		}
		if wanted[matchKey(c.artist)] {
			return c.url
		}
		for _, name := range SplitArtistNames(c.artist) {
			if wanted[matchKey(name)] {
				return c.url
			}
		}
	}
	return ""
}

func matchCoverByUniqueTitle(candidates []coverCandidate, album string) string {
	var match string
	artists := make(map[string]bool)
	for _, c := range candidates {
		if !titlesMatch(c.title, album) {
			continue
		}
		if match == "" {
			match = c.url
		}
		artists[matchKey(c.artist)] = true
	}
	if len(artists) != 1 {
		return ""
	}
	return match
}

func titlesMatch(a, b string) bool {
	return matchKey(releaseTypeSuffix.ReplaceAllString(a, "")) == matchKey(releaseTypeSuffix.ReplaceAllString(b, ""))
}

func matchKey(s string) string {
	return strings.ToLower(deezer.NormalizeName(s))
}

func searchITunesAlbums(ctx context.Context, term string) ([]coverCandidate, error) {
	u, err := url.Parse(itunesSearchURL)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("term", term)
	q.Set("entity", "album")
	q.Set("limit", strconv.Itoa(coverSearchLimit))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := coverHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ingest: iTunes cover search returned status %d", resp.StatusCode)
	}

	var result struct {
		Results []struct {
			ArtistName     string `json:"artistName"`
			CollectionName string `json:"collectionName"`
			ArtworkURL100  string `json:"artworkUrl100"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	candidates := make([]coverCandidate, 0, len(result.Results))
	for _, r := range result.Results {
		if r.ArtworkURL100 == "" {
			continue
		}
		candidates = append(candidates, coverCandidate{
			artist: r.ArtistName,
			title:  r.CollectionName,
			url:    strings.Replace(r.ArtworkURL100, itunesArtworkSmall, itunesArtworkLarge, 1),
		})
	}
	return candidates, nil
}

func searchDeezerAlbums(ctx context.Context, query string) ([]coverCandidate, error) {
	albums, err := coverDeezer.SearchAlbums(ctx, query)
	if err != nil {
		return nil, err
	}
	candidates := make([]coverCandidate, 0, len(albums))
	for _, a := range albums {
		cover := a.LargeCover()
		if cover == "" {
			continue
		}
		candidates = append(candidates, coverCandidate{artist: a.Artist.Name, title: a.Title, url: cover})
	}
	return candidates, nil
}

func DownloadCoverArt(ctx context.Context, imageURL, destPath string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return err
	}
	resp, err := coverHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ingest: downloading cover art returned status %d", resp.StatusCode)
	}
	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()

	_, err = io.Copy(out, resp.Body)
	return err
}
