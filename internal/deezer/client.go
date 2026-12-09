// Package deezer is a small client for Deezer's public API. It needs no API
// key and is shared by artist-photo backfills and the external-metadata
// endpoints.
package deezer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultBaseURL = "https://api.deezer.com"

	searchArtistLimit = 5
	searchAlbumLimit  = 10
	relatedLimit      = 20

	defaultCacheTTL     = 24 * time.Hour
	defaultCacheEntries = 512
	maxResponseBytes    = 8 << 20

	// noPictureHash is the MD5 of an empty string, which Deezer embeds in
	// the picture URL of artists without a real photo.
	noPictureHash = "d41d8cd98f00b204e9800998ecf8427e"
)

// Artist is the subset of Deezer's artist object Sonora uses.
type Artist struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Picture       string `json:"picture"`
	PictureSmall  string `json:"picture_small"`
	PictureMedium string `json:"picture_medium"`
	PictureBig    string `json:"picture_big"`
	PictureXL     string `json:"picture_xl"`
}

// SmallImage returns the smallest usable picture URL.
func (a Artist) SmallImage() string {
	return firstImage(a.PictureSmall, a.PictureMedium, a.PictureBig, a.PictureXL, a.Picture)
}

// MediumImage returns a medium picture URL.
func (a Artist) MediumImage() string {
	return firstImage(a.PictureMedium, a.PictureBig, a.PictureXL, a.Picture, a.PictureSmall)
}

// LargeImage returns the largest usable picture URL.
func (a Artist) LargeImage() string {
	return firstImage(a.PictureXL, a.PictureBig, a.PictureMedium, a.Picture, a.PictureSmall)
}

// Album is the subset of Deezer's album object Sonora uses.
type Album struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Artist      Artist `json:"artist"`
	Cover       string `json:"cover"`
	CoverSmall  string `json:"cover_small"`
	CoverMedium string `json:"cover_medium"`
	CoverBig    string `json:"cover_big"`
	CoverXL     string `json:"cover_xl"`
}

// LargeCover returns the largest usable cover URL.
func (a Album) LargeCover() string {
	return firstImage(a.CoverXL, a.CoverBig, a.CoverMedium, a.Cover, a.CoverSmall)
}

// Track is the subset of Deezer's track object Sonora uses for top songs.
type Track struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// Client calls Deezer's public API. The zero value is usable; HTTPClient,
// BaseURL and the cache settings are exported so callers and tests can
// adjust them.
type Client struct {
	HTTPClient      *http.Client
	BaseURL         string
	CacheTTL        time.Duration
	MaxCacheEntries int

	mu    sync.Mutex
	cache map[string]cachedResponse
}

type cachedResponse struct {
	body     []byte
	storedAt time.Time
}

type apiErrorResponse struct {
	Error *APIError `json:"error"`
}

// APIError is the error object Deezer returns with HTTP 200 on failure.
type APIError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Code    int    `json:"code"`
}

// NewClient returns a client using httpClient and Deezer's public API.
func NewClient(httpClient *http.Client) *Client {
	return &Client{HTTPClient: httpClient}
}

// apostrophes folds the typographic apostrophes catalogs use (Deezer writes
// "CAN′T" with a prime) onto the ASCII one most file tags use.
var apostrophes = strings.NewReplacer("\u2019", "'", "\u2018", "'", "\u2032", "'", "\u02bc", "'", "`", "'")

// NormalizeName collapses whitespace and folds apostrophe variants, and is
// used for case-insensitive exact matches: Deezer's search fuzzy-matches, so
// a result is only accepted when its normalized name equals the wanted name.
func NormalizeName(name string) string {
	return strings.Join(strings.Fields(apostrophes.Replace(name)), " ")
}

// IsPlaceholderImage reports whether a Deezer image URL has no real picture.
func IsPlaceholderImage(imageURL string) bool {
	return imageURL == "" || strings.Contains(imageURL, noPictureHash)
}

func firstImage(candidates ...string) string {
	for _, candidate := range candidates {
		if !IsPlaceholderImage(candidate) {
			return candidate
		}
	}
	return ""
}

// SearchArtist returns the first search result whose name exactly matches
// name, or nil when there is no exact match. An exact match without a real
// photo is still returned because its ID is useful for related artists.
func (c *Client) SearchArtist(ctx context.Context, name string) (*Artist, error) {
	var result struct {
		Data []Artist `json:"data"`
	}
	query := url.Values{"q": {name}, "limit": {strconv.Itoa(searchArtistLimit)}}
	if err := c.get(ctx, "/search/artist", query, &result); err != nil {
		return nil, err
	}
	wanted := NormalizeName(name)
	for i := range result.Data {
		if strings.EqualFold(NormalizeName(result.Data[i].Name), wanted) {
			return &result.Data[i], nil
		}
	}
	return nil, nil
}

// Artist returns a Deezer artist by ID.
func (c *Client) Artist(ctx context.Context, id int64) (*Artist, error) {
	var artist Artist
	if err := c.get(ctx, fmt.Sprintf("/artist/%d", id), nil, &artist); err != nil {
		return nil, err
	}
	return &artist, nil
}

// RelatedArtists returns the artists Deezer considers related to id.
func (c *Client) RelatedArtists(ctx context.Context, id int64, limit int) ([]Artist, error) {
	if limit <= 0 {
		limit = relatedLimit
	}
	var result struct {
		Data []Artist `json:"data"`
	}
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	if err := c.get(ctx, fmt.Sprintf("/artist/%d/related", id), query, &result); err != nil {
		return nil, err
	}
	return result.Data, nil
}

// TopTracks returns an artist's most popular tracks on Deezer.
func (c *Client) TopTracks(ctx context.Context, id int64, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 50
	}
	var result struct {
		Data []Track `json:"data"`
	}
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	if err := c.get(ctx, fmt.Sprintf("/artist/%d/top", id), query, &result); err != nil {
		return nil, err
	}
	return result.Data, nil
}

// SearchAlbum returns the first album whose artist and title exactly match,
// or nil when there is no exact match.
func (c *Client) SearchAlbum(ctx context.Context, artistName, title string) (*Album, error) {
	albums, err := c.SearchAlbums(ctx, artistName+" "+title)
	if err != nil {
		return nil, err
	}
	wantedArtist := NormalizeName(artistName)
	wantedTitle := NormalizeName(title)
	for i := range albums {
		album := &albums[i]
		if strings.EqualFold(NormalizeName(album.Title), wantedTitle) &&
			strings.EqualFold(NormalizeName(album.Artist.Name), wantedArtist) {
			return album, nil
		}
	}
	return nil, nil
}

// SearchAlbums returns Deezer's fuzzy album search results for query,
// unfiltered; callers decide what counts as a match.
func (c *Client) SearchAlbums(ctx context.Context, query string) ([]Album, error) {
	var result struct {
		Data []Album `json:"data"`
	}
	values := url.Values{"q": {query}, "limit": {strconv.Itoa(searchAlbumLimit)}}
	if err := c.get(ctx, "/search/album", values, &result); err != nil {
		return nil, err
	}
	return result.Data, nil
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	rawURL := strings.TrimRight(c.baseURL(), "/") + path
	if encoded := query.Encode(); encoded != "" {
		rawURL += "?" + encoded
	}

	body, err := c.fetch(ctx, rawURL)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("deezer: decoding response: %w", err)
	}
	return nil
}

func (c *Client) fetch(ctx context.Context, rawURL string) ([]byte, error) {
	if body, ok := c.cached(rawURL); ok {
		return body, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("deezer: request %s returned status %d", rawURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}
	// Deezer reports quota and other failures with HTTP 200 and an error
	// body; treating those as an empty result would hide an outage.
	var apiErr apiErrorResponse
	if err := json.Unmarshal(body, &apiErr); err != nil {
		return nil, fmt.Errorf("deezer: decoding response: %w", err)
	}
	if apiErr.Error != nil {
		return nil, fmt.Errorf("deezer: API error: %s (code %d)", apiErr.Error.Message, apiErr.Error.Code)
	}

	c.store(rawURL, body)
	return body, nil
}

func (c *Client) baseURL() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return DefaultBaseURL
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

func (c *Client) cacheTTL() time.Duration {
	if c.CacheTTL == 0 {
		return defaultCacheTTL
	}
	return c.CacheTTL
}

func (c *Client) maxCacheEntries() int {
	if c.MaxCacheEntries <= 0 {
		return defaultCacheEntries
	}
	return c.MaxCacheEntries
}

func (c *Client) cached(rawURL string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.cache[rawURL]
	if !ok {
		return nil, false
	}
	if time.Since(entry.storedAt) >= c.cacheTTL() {
		delete(c.cache, rawURL)
		return nil, false
	}
	return entry.body, true
}

func (c *Client) store(rawURL string, body []byte) {
	if c.CacheTTL < 0 {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.cache == nil {
		c.cache = make(map[string]cachedResponse)
	}
	if len(c.cache) >= c.maxCacheEntries() {
		now := time.Now()
		for key, entry := range c.cache {
			if now.Sub(entry.storedAt) >= c.cacheTTL() {
				delete(c.cache, key)
			}
		}
	}
	// The cache is only an optimisation; when a large library still fills
	// it, dropping an entry is preferable to unbounded memory growth.
	for len(c.cache) >= c.maxCacheEntries() {
		for key := range c.cache {
			delete(c.cache, key)
			break
		}
	}
	c.cache[rawURL] = cachedResponse{body: body, storedAt: time.Now()}
}
