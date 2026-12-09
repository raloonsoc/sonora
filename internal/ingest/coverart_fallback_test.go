package ingest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raloonsoc/sonora/internal/deezer"
)

type fakeAlbum struct {
	artist, title, cover string
}

// fakeCoverCatalogs serves iTunes and Deezer album searches. Results are keyed
// by the exact search term; unknown terms return no results.
func fakeCoverCatalogs(t *testing.T, itunes, deezerResults map[string][]fakeAlbum) {
	t.Helper()

	itunesSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var results []map[string]string
		for _, a := range itunes[r.URL.Query().Get("term")] {
			results = append(results, map[string]string{
				"artistName":     a.artist,
				"collectionName": a.title,
				"artworkUrl100":  a.cover,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	t.Cleanup(itunesSrv.Close)

	deezerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data []map[string]any
		for _, a := range deezerResults[r.URL.Query().Get("q")] {
			data = append(data, map[string]any{
				"title":    a.title,
				"artist":   map[string]string{"name": a.artist},
				"cover_xl": a.cover,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(deezerSrv.Close)

	prevURL, prevDeezer := itunesSearchURL, coverDeezer
	itunesSearchURL = itunesSrv.URL
	coverDeezer = deezer.NewClient(deezerSrv.Client())
	coverDeezer.BaseURL = deezerSrv.URL
	t.Cleanup(func() { itunesSearchURL, coverDeezer = prevURL, prevDeezer })
}

func TestFetchCoverArtURL_SkipsFirstResultFromAnotherArtist(t *testing.T) {
	fakeCoverCatalogs(t, map[string][]fakeAlbum{
		"BAILEY CAN'T KILL ME": {
			{"SWV", "New Beginning", "https://itunes.test/swv/100x100bb.jpg"},
			{"BAILEY", "CAN′T KILL ME - Single", "https://itunes.test/bailey/100x100bb.jpg"},
		},
	}, nil)

	got, err := FetchCoverArtURL(t.Context(), "BAILEY", "CAN'T KILL ME")
	if err != nil {
		t.Fatalf("FetchCoverArtURL: %v", err)
	}
	if want := "https://itunes.test/bailey/600x600bb.jpg"; got != want {
		t.Errorf("cover = %q, want %q", got, want)
	}
}

func TestFetchCoverArtURL_MatchesAnyCreditedArtist(t *testing.T) {
	fakeCoverCatalogs(t, nil, map[string][]fakeAlbum{
		"Main & Guest Duets": {{"Guest", "Duets", "https://deezer.test/duets.jpg"}},
	})

	got, err := FetchCoverArtURL(t.Context(), "Main & Guest", "Duets")
	if err != nil {
		t.Fatalf("FetchCoverArtURL: %v", err)
	}
	if want := "https://deezer.test/duets.jpg"; got != want {
		t.Errorf("cover = %q, want %q", got, want)
	}
}

func TestFetchCoverArtURL_FallsBackToDeezerTitleUnderAnotherArtistName(t *testing.T) {
	fakeCoverCatalogs(t, nil, map[string][]fakeAlbum{
		"4SHOBOIZ Vol. 2: 4SHOVILLE": {{"Jay Park", "4SHOBOIZ Vol. 2: 4SHOVILLE", "https://deezer.test/4shoville.jpg"}},
	})

	got, err := FetchCoverArtURL(t.Context(), "박재범 & LNGSHOT", "4SHOBOIZ Vol. 2: 4SHOVILLE")
	if err != nil {
		t.Fatalf("FetchCoverArtURL: %v", err)
	}
	if want := "https://deezer.test/4shoville.jpg"; got != want {
		t.Errorf("cover = %q, want %q", got, want)
	}
}

func TestFetchCoverArtURL_RejectsAmbiguousTitleFromOtherArtists(t *testing.T) {
	fakeCoverCatalogs(t, map[string][]fakeAlbum{
		"Greatest Hits": {
			{"Queen", "Greatest Hits", "https://itunes.test/queen/100x100bb.jpg"},
			{"ABBA", "Greatest Hits", "https://itunes.test/abba/100x100bb.jpg"},
		},
	}, nil)

	got, err := FetchCoverArtURL(t.Context(), "Local Band", "Greatest Hits")
	if err != nil {
		t.Fatalf("FetchCoverArtURL: %v", err)
	}
	if got != "" {
		t.Errorf("cover = %q, want none for an ambiguous title", got)
	}
}

func TestFetchCoverArtURL_RejectsResultsWithAnotherTitle(t *testing.T) {
	fakeCoverCatalogs(t, map[string][]fakeAlbum{
		"BAILEY CAN'T KILL ME": {{"SWV", "New Beginning", "https://itunes.test/swv/100x100bb.jpg"}},
	}, nil)

	got, err := FetchCoverArtURL(t.Context(), "BAILEY", "CAN'T KILL ME")
	if err != nil {
		t.Fatalf("FetchCoverArtURL: %v", err)
	}
	if got != "" {
		t.Errorf("cover = %q, want none", got)
	}
}
