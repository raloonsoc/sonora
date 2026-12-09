package deezer

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsPlaceholderImage(t *testing.T) {
	cases := map[string]bool{
		"": true,
		"https://cdn-images.dzcdn.net/images/artist/d41d8cd98f00b204e9800998ecf8427e/1000x1000-000000-80-0-0.jpg": true,
		"https://cdn-images.dzcdn.net/images/artist/96b688020014a21cb80a0268b90287f5/1000x1000-000000-80-0-0.jpg": false,
	}
	for imageURL, want := range cases {
		if got := IsPlaceholderImage(imageURL); got != want {
			t.Errorf("IsPlaceholderImage(%q) = %v, want %v", imageURL, got, want)
		}
	}
}

func TestArtistImageFallbacks(t *testing.T) {
	artist := Artist{
		PictureSmall: "https://example.com/small.jpg",
		PictureBig:   "https://example.com/big.jpg",
		PictureXL:    "https://cdn-images.dzcdn.net/images/artist/d41d8cd98f00b204e9800998ecf8427e/1000x1000.jpg",
	}
	if got := artist.LargeImage(); got != "https://example.com/big.jpg" {
		t.Errorf("LargeImage() = %q, want the big fallback", got)
	}
	if got := artist.SmallImage(); got != "https://example.com/small.jpg" {
		t.Errorf("SmallImage() = %q", got)
	}
	if got := (Artist{PictureXL: artist.PictureXL}).LargeImage(); got != "" {
		t.Errorf("LargeImage() = %q, want empty when only a placeholder exists", got)
	}
}

func TestSearchArtist_ExactMatchOnly(t *testing.T) {
	srv := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search/artist" {
			t.Errorf("path = %q, want /search/artist", r.URL.Path)
		}
		if got := r.URL.Query().Get("limit"); got != "5" {
			t.Errorf("limit = %q, want 5", got)
		}
		_, _ = w.Write([]byte(`{"data":[
			{"id":1,"name":"Frank Churchill","picture_xl":"https://example.com/frank.jpg"},
			{"id":399,"name":"  RADIOHEAD ","picture_xl":"https://example.com/radiohead.jpg"}
		]}`))
	})

	artist, err := NewClient(srv.Client()).withURL(srv.URL).SearchArtist(t.Context(), "Radiohead")
	if err != nil {
		t.Fatalf("SearchArtist: %v", err)
	}
	if artist == nil || artist.ID != 399 {
		t.Fatalf("artist = %#v, want Radiohead with Deezer ID 399", artist)
	}
}

func TestSearchArtist_NoExactMatch(t *testing.T) {
	srv := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":1,"name":"Frank Churchill"}]}`))
	})

	artist, err := NewClient(srv.Client()).withURL(srv.URL).SearchArtist(t.Context(), "Unknown Artist")
	if err != nil {
		t.Fatalf("SearchArtist: %v", err)
	}
	if artist != nil {
		t.Errorf("artist = %#v, want nil for a fuzzy-only match", artist)
	}
}

func TestSearchArtist_ReturnsPlaceholderMatchForID(t *testing.T) {
	srv := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":7,"name":"Nobody","picture_xl":"https://cdn-images.dzcdn.net/images/artist/d41d8cd98f00b204e9800998ecf8427e/1000x1000.jpg"}]}`))
	})

	artist, err := NewClient(srv.Client()).withURL(srv.URL).SearchArtist(t.Context(), "Nobody")
	if err != nil {
		t.Fatalf("SearchArtist: %v", err)
	}
	if artist == nil || artist.ID != 7 {
		t.Fatalf("artist = %#v, want a match with ID 7", artist)
	}
	if artist.LargeImage() != "" {
		t.Error("placeholder image must not be exposed as a real picture")
	}
}

func TestSearchArtist_ErrorBody(t *testing.T) {
	srv := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"error":{"type":"Exception","message":"Quota limit exceeded","code":4}}`))
	})

	_, err := NewClient(srv.Client()).withURL(srv.URL).SearchArtist(t.Context(), "Radiohead")
	if err == nil {
		t.Fatal("expected an error for Deezer's HTTP-200 error body")
	}
}

func TestSearchArtist_NonOKStatus(t *testing.T) {
	srv := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	_, err := NewClient(srv.Client()).withURL(srv.URL).SearchArtist(t.Context(), "Radiohead")
	if err == nil {
		t.Fatal("expected an error for a non-200 status")
	}
}

func TestRelatedArtists(t *testing.T) {
	srv := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/artist/399/related" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("limit"); got != "7" {
			t.Errorf("limit = %q, want 7", got)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":1,"name":"Portishead"}]}`))
	})

	artists, err := NewClient(srv.Client()).withURL(srv.URL).RelatedArtists(t.Context(), 399, 7)
	if err != nil {
		t.Fatalf("RelatedArtists: %v", err)
	}
	if len(artists) != 1 || artists[0].Name != "Portishead" {
		t.Errorf("artists = %#v", artists)
	}
}

func TestTopTracks(t *testing.T) {
	srv := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/artist/399/top" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":1,"title":"Creep"},{"id":2,"title":"Karma Police"}]}`))
	})

	tracks, err := NewClient(srv.Client()).withURL(srv.URL).TopTracks(t.Context(), 399, 10)
	if err != nil {
		t.Fatalf("TopTracks: %v", err)
	}
	if len(tracks) != 2 || tracks[0].Title != "Creep" {
		t.Errorf("tracks = %#v", tracks)
	}
}

func TestSearchAlbum_ExactArtistAndTitle(t *testing.T) {
	srv := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search/album" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("q"); got != "Radiohead OK Computer" {
			t.Errorf("q = %q", got)
		}
		_, _ = w.Write([]byte(`{"data":[
			{"id":1,"title":"OK Computer","artist":{"id":1,"name":"Various Artists"},"cover_xl":"https://example.com/wrong.jpg"},
			{"id":2,"title":"OK Computer","artist":{"id":399,"name":" radiohead "},"cover_xl":"https://example.com/right.jpg"}
		]}`))
	})

	album, err := NewClient(srv.Client()).withURL(srv.URL).SearchAlbum(t.Context(), "Radiohead", "OK Computer")
	if err != nil {
		t.Fatalf("SearchAlbum: %v", err)
	}
	if album == nil || album.ID != 2 {
		t.Fatalf("album = %#v, want the exact artist and title match", album)
	}
}

func TestClient_CachesSuccessfulResponses(t *testing.T) {
	var calls atomic.Int32
	srv := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"data":[]}`))
	})

	client := NewClient(srv.Client()).withURL(srv.URL)
	client.CacheTTL = time.Hour
	if _, err := client.SearchArtist(t.Context(), "Radiohead"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SearchArtist(t.Context(), "Radiohead"); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("HTTP calls = %d, want 1 with the response cache", got)
	}
}

func TestClient_CacheExpires(t *testing.T) {
	var calls atomic.Int32
	srv := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"data":[]}`))
	})

	client := NewClient(srv.Client()).withURL(srv.URL)
	client.CacheTTL = time.Millisecond
	if _, err := client.SearchArtist(t.Context(), "Radiohead"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := client.SearchArtist(t.Context(), "Radiohead"); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("HTTP calls = %d, want 2 after the cache entry expired", got)
	}
}

func testServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func (c *Client) withURL(rawURL string) *Client {
	c.BaseURL = rawURL
	return c
}

func TestNormalizeName_FoldsApostropheVariants(t *testing.T) {
	for _, name := range []string{"CAN′T  KILL ME", "CAN’T KILL ME", "CAN`T KILL ME"} {
		if got := NormalizeName(name); got != "CAN'T KILL ME" {
			t.Errorf("NormalizeName(%q) = %q, want %q", name, got, "CAN'T KILL ME")
		}
	}
}
