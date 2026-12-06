package ingest

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raloonsoc/sonora/internal/deezer"
)

func testDeezerFetcher(t *testing.T, body string, status int) ArtistImageFetcher {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	client := deezer.NewClient(srv.Client())
	client.BaseURL = srv.URL
	return NewDeezerArtistImageFetcher(client)
}

func TestDeezerArtistImageFetcher_ReturnsPictureAndID(t *testing.T) {
	fetcher := testDeezerFetcher(t, `{"data":[{"id":399,"name":"Radiohead","picture_xl":"https://example.com/radiohead.jpg"}]}`, http.StatusOK)

	got, err := fetcher(t.Context(), "Radiohead")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.URL != "https://example.com/radiohead.jpg" {
		t.Errorf("URL = %q", got.URL)
	}
	if got.DeezerID != 399 {
		t.Errorf("DeezerID = %d, want 399", got.DeezerID)
	}
}

func TestDeezerArtistImageFetcher_PlaceholderKeepsID(t *testing.T) {
	fetcher := testDeezerFetcher(t, `{"data":[{"id":7,"name":"Nobody","picture_xl":"https://cdn-images.dzcdn.net/images/artist/d41d8cd98f00b204e9800998ecf8427e/1000x1000.jpg"}]}`, http.StatusOK)

	got, err := fetcher(t.Context(), "Nobody")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.URL != "" {
		t.Errorf("URL = %q, want empty for a placeholder image", got.URL)
	}
	if got.DeezerID != 7 {
		t.Errorf("DeezerID = %d, want 7", got.DeezerID)
	}
}

func TestDeezerArtistImageFetcher_NoExactMatch(t *testing.T) {
	fetcher := testDeezerFetcher(t, `{"data":[{"id":1,"name":"Frank Churchill"}]}`, http.StatusOK)

	got, err := fetcher(t.Context(), "Various Artists")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.DeezerID != 0 || got.URL != "" {
		t.Errorf("got %#v, want an empty result", got)
	}
}

func TestDeezerArtistImageFetcher_Error(t *testing.T) {
	fetcher := testDeezerFetcher(t, `{"error":{"message":"Quota limit exceeded","code":4}}`, http.StatusOK)

	if _, err := fetcher(t.Context(), "Radiohead"); err == nil {
		t.Fatal("expected an error body to be reported")
	}
}
