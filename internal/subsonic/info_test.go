package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/deezer"
	"github.com/raloonsoc/sonora/internal/rest"
)

type testArtistInfo struct {
	Biography      string              `json:"biography"`
	SmallImageURL  string              `json:"smallImageUrl"`
	MediumImageURL string              `json:"mediumImageUrl"`
	LargeImageURL  string              `json:"largeImageUrl"`
	SimilarArtist  []testSimilarArtist `json:"similarArtist"`
}

type testSimilarArtist struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	CoverArt       string `json:"coverArt"`
	ArtistImageURL string `json:"artistImageUrl"`
}

type testAlbumInfo struct {
	Notes          string `json:"notes"`
	SmallImageURL  string `json:"smallImageUrl"`
	MediumImageURL string `json:"mediumImageUrl"`
	LargeImageURL  string `json:"largeImageUrl"`
}

type testSongEntry struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Genre string `json:"genre"`
}

type testSongs struct {
	Song []testSongEntry `json:"song"`
}

func seedInfoArtist(t *testing.T, queries *sqlc.Queries, name string, titles ...string) (sqlc.Artist, sqlc.Album, []sqlc.Track) {
	t.Helper()
	ctx := t.Context()
	artist, err := queries.CreateArtist(ctx, name)
	if err != nil {
		t.Fatalf("creating artist %q: %v", name, err)
	}
	album, err := queries.CreateAlbum(ctx, sqlc.CreateAlbumParams{Title: name + " Album", ArtistID: artist.ID})
	if err != nil {
		t.Fatalf("creating album for %q: %v", name, err)
	}
	tracks := make([]sqlc.Track, 0, len(titles))
	for i, title := range titles {
		track, err := queries.CreateTrack(ctx, sqlc.CreateTrackParams{
			Title:           title,
			AlbumID:         album.ID,
			ArtistID:        artist.ID,
			Genre:           "Rock",
			TrackNumber:     int32(i + 1),
			DurationSeconds: 180,
			Path:            "/music/" + name + "/" + title + ".flac",
			Format:          "flac",
		})
		if err != nil {
			t.Fatalf("creating track %q: %v", title, err)
		}
		if err := queries.CreateTrackArtist(ctx, sqlc.CreateTrackArtistParams{
			TrackID: track.ID, ArtistID: artist.ID, Position: 0,
		}); err != nil {
			t.Fatalf("linking track %q: %v", title, err)
		}
		tracks = append(tracks, track)
	}
	return artist, album, tracks
}

func scrobble(t *testing.T, queries *sqlc.Queries, track sqlc.Track, times int) {
	t.Helper()
	for range times {
		if err := queries.ScrobbleTrack(t.Context(), sqlc.ScrobbleTrackParams{ID: track.ID}); err != nil {
			t.Fatalf("scrobbling %q: %v", track.Title, err)
		}
	}
}

// newInfoDeezer fakes the handful of Deezer endpoints the info handlers use.
// topTitles overrides the top-tracks response; nil keeps the default.
func newInfoDeezer(t *testing.T, topTitles ...string) (*deezer.Client, *atomic.Int32) {
	t.Helper()
	if topTitles == nil {
		topTitles = []string{"Other Track", "Seed Track"}
	}
	var calls atomic.Int32
	artist := deezer.Artist{
		ID:            42,
		Name:          "Seed Artist",
		PictureSmall:  "https://cdn.example/small.jpg",
		PictureMedium: "https://cdn.example/medium.jpg",
		PictureXL:     "https://cdn.example/xl.jpg",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search/artist":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []deezer.Artist{artist}})
		case "/artist/42":
			_ = json.NewEncoder(w).Encode(artist)
		case "/artist/42/related":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []deezer.Artist{
				{ID: 7, Name: "Related Local"},
				{ID: 8, Name: "Remote Only"},
			}})
		case "/artist/42/top":
			tracks := make([]deezer.Track, 0, len(topTitles))
			for i, title := range topTitles {
				tracks = append(tracks, deezer.Track{ID: int64(i + 1), Title: title})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": tracks})
		case "/search/album":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []deezer.Album{{
				ID:          9,
				Title:       "Seed Artist Album",
				Artist:      deezer.Artist{ID: 42, Name: "Seed Artist"},
				CoverSmall:  "https://cdn.example/cover-small.jpg",
				CoverMedium: "https://cdn.example/cover-medium.jpg",
				CoverXL:     "https://cdn.example/cover-xl.jpg",
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client := deezer.NewClient(server.Client())
	client.BaseURL = server.URL
	return client, &calls
}

func newFailingDeezer(t *testing.T) *deezer.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	client := deezer.NewClient(server.Client())
	client.BaseURL = server.URL
	return client
}

func TestGetArtistInfoHandler_UsesDeezerAndStoresID(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist, _, _ := seedInfoArtist(t, queries, "Seed Artist", "Seed Track")
	related, _, _ := seedInfoArtist(t, queries, "Related Local", "Related Track")
	client, calls := newInfoDeezer(t)
	h := &Handler{Queries: queries, ExternalInfo: true, Deezer: client}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getArtistInfo?u=alice&id="+artist.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetArtistInfoHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Response struct {
			ArtistInfo testArtistInfo `json:"artistInfo"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding artist info: %v\nbody: %s", err, rec.Body.String())
	}
	info := payload.Response.ArtistInfo
	if info.Biography != "" {
		t.Errorf("biography = %q, want empty", info.Biography)
	}
	if info.SmallImageURL != "https://cdn.example/small.jpg" ||
		info.MediumImageURL != "https://cdn.example/medium.jpg" ||
		info.LargeImageURL != "https://cdn.example/xl.jpg" {
		t.Errorf("images = %q / %q / %q", info.SmallImageURL, info.MediumImageURL, info.LargeImageURL)
	}
	if len(info.SimilarArtist) != 1 {
		t.Fatalf("similar artists = %+v, want only the local one", info.SimilarArtist)
	}
	if info.SimilarArtist[0].ID != related.ID.String() || info.SimilarArtist[0].Name != "Related Local" {
		t.Errorf("similar artist = %+v, want local Related Local", info.SimilarArtist[0])
	}
	if calls.Load() == 0 {
		t.Error("Deezer was never called")
	}

	stored, err := queries.GetArtist(t.Context(), artist.ID)
	if err != nil {
		t.Fatalf("reloading artist: %v", err)
	}
	if !stored.DeezerID.Valid || stored.DeezerID.Int64 != 42 {
		t.Errorf("stored Deezer id = %+v, want 42", stored.DeezerID)
	}
	if stored.ImageUrl != "https://cdn.example/xl.jpg" {
		t.Errorf("stored image = %q, want Deezer xl picture", stored.ImageUrl)
	}

	req = handlerRequest(t, queries, http.MethodGet,
		"/rest/getArtistInfo2?u=alice&id="+artist.ID.String()+"&includeNotPresent=true&f=json")
	rec = httptest.NewRecorder()
	h.GetArtistInfo2Handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("v2 status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload2 struct {
		Response struct {
			ArtistInfo2 testArtistInfo `json:"artistInfo2"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload2); err != nil {
		t.Fatalf("decoding artist info 2: %v\nbody: %s", err, rec.Body.String())
	}
	similar := payload2.Response.ArtistInfo2.SimilarArtist
	if len(similar) != 2 {
		t.Fatalf("similar artists with includeNotPresent = %+v, want 2", similar)
	}
	for _, entry := range similar {
		if entry.Name == "Remote Only" && entry.ID != "" {
			t.Errorf("non-local similar artist has id %q", entry.ID)
		}
	}
}

func TestGetArtistInfoHandler_DisabledUsesStoredImageWithoutDeezer(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist, _, _ := seedInfoArtist(t, queries, "Seed Artist", "Seed Track")
	if err := queries.UpdateArtistImageURL(t.Context(), sqlc.UpdateArtistImageURLParams{
		ID: artist.ID, ImageUrl: "https://local.example/artist.jpg",
	}); err != nil {
		t.Fatalf("storing image: %v", err)
	}
	client, calls := newInfoDeezer(t)
	h := &Handler{Queries: queries, ExternalInfo: false, Deezer: client}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getArtistInfo?u=alice&id="+artist.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetArtistInfoHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Response struct {
			ArtistInfo testArtistInfo `json:"artistInfo"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding artist info: %v", err)
	}
	info := payload.Response.ArtistInfo
	if info.SmallImageURL != "https://local.example/artist.jpg" ||
		info.MediumImageURL != "https://local.example/artist.jpg" ||
		info.LargeImageURL != "https://local.example/artist.jpg" {
		t.Errorf("images = %q / %q / %q, want stored image", info.SmallImageURL, info.MediumImageURL, info.LargeImageURL)
	}
	if len(info.SimilarArtist) != 0 {
		t.Errorf("similar artists = %+v, want none when disabled", info.SimilarArtist)
	}
	if calls.Load() != 0 {
		t.Errorf("Deezer calls = %d, want 0 when disabled", calls.Load())
	}
}

func TestGetArtistInfoHandler_ResolvesAlbumAndSongIDs(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	_, album, tracks := seedInfoArtist(t, queries, "Seed Artist", "Seed Track")
	h := &Handler{Queries: queries}

	for name, id := range map[string]pgtype.UUID{"album": album.ID, "song": tracks[0].ID} {
		req := handlerRequest(t, queries, http.MethodGet, "/rest/getArtistInfo?u=alice&id="+id.String()+"&f=json")
		rec := httptest.NewRecorder()
		h.GetArtistInfoHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", name, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"artistInfo"`) {
			t.Errorf("%s response has no artistInfo: %s", name, rec.Body.String())
		}
	}
}

func TestGetArtistInfoHandler_Errors(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	tests := []struct {
		name   string
		target string
		code   int
	}{
		{"missing id", "/rest/getArtistInfo?u=alice", rest.CodeMissingParameter},
		{"invalid id", "/rest/getArtistInfo?u=alice&id=nope", rest.CodeGeneric},
		{"unknown id", "/rest/getArtistInfo?u=alice&id=11111111-1111-1111-1111-111111111111", rest.CodeDataNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.GetArtistInfoHandler(rec, handlerRequest(t, queries, http.MethodGet, test.target))
			assertErrorResponse(t, rec, test.code)
		})
	}

	req := httptest.NewRequest(http.MethodGet, "/rest/getArtistInfo?id=11111111-1111-1111-1111-111111111111", nil)
	rec := httptest.NewRecorder()
	h.GetArtistInfoHandler(rec, req)
	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestAlbumInfo2ResponseUsesAlbumInfoKey(t *testing.T) {
	resp := albumInfo2SubsonicResponse{
		baseResponse: newBaseResponse(),
		AlbumInfo:    albumInfoEntry{Notes: "notes"},
	}

	jsonBody, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshaling JSON: %v", err)
	}
	var jsonShape map[string]any
	if err := json.Unmarshal(jsonBody, &jsonShape); err != nil {
		t.Fatalf("unmarshaling JSON: %v", err)
	}
	if _, ok := jsonShape["albumInfo"]; !ok {
		t.Errorf("JSON response has no albumInfo key: %s", jsonBody)
	}
	if _, ok := jsonShape["albumInfo2"]; ok {
		t.Errorf("JSON response uses albumInfo2: %s", jsonBody)
	}

	xmlBody, err := xml.Marshal(resp)
	if err != nil {
		t.Fatalf("marshaling XML: %v", err)
	}
	if !strings.Contains(string(xmlBody), "<albumInfo>") {
		t.Errorf("XML response has no albumInfo element: %s", xmlBody)
	}
	if strings.Contains(string(xmlBody), "<albumInfo2>") {
		t.Errorf("XML response uses albumInfo2: %s", xmlBody)
	}
}

func TestGetAlbumInfoHandler_BuildsCoverURLsAndDeezerLargeImage(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	_, album, tracks := seedInfoArtist(t, queries, "Seed Artist", "Seed Track")
	if err := queries.UpdateAlbumCoverArt(t.Context(), sqlc.UpdateAlbumCoverArtParams{
		ID: album.ID, CoverArtPath: "/cache/covers/seed.jpg",
	}); err != nil {
		t.Fatalf("storing cover: %v", err)
	}
	client, calls := newInfoDeezer(t)
	h := &Handler{Queries: queries, ExternalInfo: true, Deezer: client}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getAlbumInfo?u=alice&id="+album.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetAlbumInfoHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Response struct {
			AlbumInfo testAlbumInfo `json:"albumInfo"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding album info: %v\nbody: %s", err, rec.Body.String())
	}
	info := payload.Response.AlbumInfo
	if info.Notes != "" {
		t.Errorf("notes = %q, want empty", info.Notes)
	}
	if info.SmallImageURL != info.MediumImageURL {
		t.Errorf("small/medium differ: %q / %q", info.SmallImageURL, info.MediumImageURL)
	}
	parsed, err := url.Parse(info.SmallImageURL)
	if err != nil || parsed.Path != "/img/"+album.ID.String() || parsed.Query().Get("sig") != h.imageSignature(album.ID.String()) {
		t.Errorf("small image URL = %q, want signed image URL", info.SmallImageURL)
	}
	if info.LargeImageURL != "https://cdn.example/cover-xl.jpg" {
		t.Errorf("large image = %q, want Deezer cover", info.LargeImageURL)
	}
	if calls.Load() == 0 {
		t.Error("Deezer was never called")
	}

	req = handlerRequest(t, queries, http.MethodGet, "/rest/getAlbumInfo2?u=alice&id="+tracks[0].ID.String()+"&f=json")
	rec = httptest.NewRecorder()
	h.GetAlbumInfo2Handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("song id status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"albumInfo"`) {
		t.Errorf("v2 response has no albumInfo: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"albumInfo2"`) {
		t.Errorf("v2 response uses the non-standard albumInfo2 key: %s", rec.Body.String())
	}
}

func TestGetAlbumInfoHandler_PrefersConfiguredPublicURL(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	_, album, _ := seedInfoArtist(t, queries, "Seed Artist", "Seed Track")
	if err := queries.UpdateAlbumCoverArt(t.Context(), sqlc.UpdateAlbumCoverArtParams{
		ID: album.ID, CoverArtPath: "/cache/covers/seed.jpg",
	}); err != nil {
		t.Fatalf("storing cover: %v", err)
	}
	h := &Handler{Queries: queries, PublicURL: "https://music.example.com/"}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getAlbumInfo?u=alice&id="+album.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetAlbumInfoHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Response struct {
			AlbumInfo testAlbumInfo `json:"albumInfo"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding album info: %v", err)
	}
	want := "https://music.example.com/img/" + album.ID.String() + "?sig=" + h.imageSignature(album.ID.String())
	if got := payload.Response.AlbumInfo.SmallImageURL; got != want {
		t.Errorf("small image URL = %q, want %q", got, want)
	}
}

func TestGetAlbumInfoHandler_DisabledDoesNotCallDeezer(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	_, album, _ := seedInfoArtist(t, queries, "Seed Artist", "Seed Track")
	client, calls := newInfoDeezer(t)
	h := &Handler{Queries: queries, ExternalInfo: false, Deezer: client}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getAlbumInfo?u=alice&id="+album.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetAlbumInfoHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if calls.Load() != 0 {
		t.Errorf("Deezer calls = %d, want 0 when disabled", calls.Load())
	}
}

func TestGetAlbumInfoHandler_Errors(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	rec := httptest.NewRecorder()
	h.GetAlbumInfoHandler(rec, handlerRequest(t, queries, http.MethodGet, "/rest/getAlbumInfo?u=alice"))
	assertErrorResponse(t, rec, rest.CodeMissingParameter)

	rec = httptest.NewRecorder()
	h.GetAlbumInfoHandler(rec, handlerRequest(t, queries, http.MethodGet,
		"/rest/getAlbumInfo?u=alice&id=11111111-1111-1111-1111-111111111111"))
	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestGetSimilarSongsHandler_UsesLocalRelatedArtists(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seed, _, seedTracks := seedInfoArtist(t, queries, "Seed Artist", "Seed Track")
	_, _, relatedTracks := seedInfoArtist(t, queries, "Related Local", "Related Track")
	client, _ := newInfoDeezer(t)
	h := &Handler{Queries: queries, ExternalInfo: true, Deezer: client}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getSimilarSongs?u=alice&id="+seed.ID.String()+"&f=json")
	rec := httptest.NewRecorder()
	h.GetSimilarSongsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Response struct {
			SimilarSongs testSongs `json:"similarSongs"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding similar songs: %v\nbody: %s", err, rec.Body.String())
	}
	songs := payload.Response.SimilarSongs.Song
	if len(songs) != 2 {
		t.Fatalf("songs = %+v, want seed and related track", songs)
	}
	got := map[string]bool{songs[0].ID: true, songs[1].ID: true}
	if !got[seedTracks[0].ID.String()] || !got[relatedTracks[0].ID.String()] {
		t.Errorf("song ids = %+v, want seed %s and related %s", songs, seedTracks[0].ID, relatedTracks[0].ID)
	}

	req = handlerRequest(t, queries, http.MethodGet, "/rest/getSimilarSongs2?u=alice&id="+seedTracks[0].ID.String()+"&f=json")
	rec = httptest.NewRecorder()
	h.GetSimilarSongs2Handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("song seed status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"similarSongs2"`) {
		t.Errorf("v2 response has no similarSongs2: %s", rec.Body.String())
	}
}

func TestGetSimilarSongsHandler_FallsBackToLocalGenre(t *testing.T) {
	tests := []struct {
		name         string
		externalInfo bool
		deezer       func(*testing.T) *deezer.Client
	}{
		{"disabled", false, func(t *testing.T) *deezer.Client {
			client, _ := newInfoDeezer(t)
			return client
		}},
		{"unavailable", true, newFailingDeezer},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			queries := testQueries(t)
			seedUser(t, queries, "alice", "pw")
			seed, _, _ := seedInfoArtist(t, queries, "Seed Artist", "Seed Track")
			seedInfoArtist(t, queries, "Rock Peer", "Rock Track")
			h := &Handler{Queries: queries, ExternalInfo: test.externalInfo, Deezer: test.deezer(t)}

			req := handlerRequest(t, queries, http.MethodGet, "/rest/getSimilarSongs?u=alice&id="+seed.ID.String()+"&f=json")
			rec := httptest.NewRecorder()
			h.GetSimilarSongsHandler(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			var payload struct {
				Response struct {
					SimilarSongs testSongs `json:"similarSongs"`
				} `json:"subsonic-response"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decoding similar songs: %v", err)
			}
			songs := payload.Response.SimilarSongs.Song
			if len(songs) != 2 {
				t.Fatalf("songs = %+v, want both Rock tracks", songs)
			}
			for _, song := range songs {
				if song.Genre != "Rock" {
					t.Errorf("song %q genre = %q, want Rock", song.Title, song.Genre)
				}
			}
		})
	}
}

func TestGetSimilarSongsHandler_Errors(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	rec := httptest.NewRecorder()
	h.GetSimilarSongsHandler(rec, handlerRequest(t, queries, http.MethodGet, "/rest/getSimilarSongs?u=alice"))
	assertErrorResponse(t, rec, rest.CodeMissingParameter)

	rec = httptest.NewRecorder()
	h.GetSimilarSongsHandler(rec, handlerRequest(t, queries, http.MethodGet,
		"/rest/getSimilarSongs?u=alice&id=11111111-1111-1111-1111-111111111111"))
	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestGetTopSongsHandler_UsesDeezerOrderThenFallsBack(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	_, _, tracks := seedInfoArtist(t, queries, "Seed Artist", "Seed Track", "Other Track")
	for _, track := range tracks {
		if track.Title == "Seed Track" {
			scrobble(t, queries, track, 5)
		}
	}
	client, _ := newInfoDeezer(t)
	h := &Handler{Queries: queries, ExternalInfo: true, Deezer: client}

	decode := func(rec *httptest.ResponseRecorder) []testSongEntry {
		t.Helper()
		var payload struct {
			Response struct {
				TopSongs testSongs `json:"topSongs"`
			} `json:"subsonic-response"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decoding top songs: %v\nbody: %s", err, rec.Body.String())
		}
		return payload.Response.TopSongs.Song
	}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getTopSongs?u=alice&artist=Seed%20Artist&f=json")
	rec := httptest.NewRecorder()
	h.GetTopSongsHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	songs := decode(rec)
	if len(songs) != 2 || songs[0].Title != "Other Track" || songs[1].Title != "Seed Track" {
		t.Errorf("Deezer-ordered songs = %+v, want Other Track then Seed Track", songs)
	}

	h.ExternalInfo = false
	rec = httptest.NewRecorder()
	h.GetTopSongsHandler(rec, handlerRequest(t, queries, http.MethodGet,
		"/rest/getTopSongs?u=alice&artist=Seed%20Artist&f=json"))
	songs = decode(rec)
	if len(songs) != 2 || songs[0].Title != "Seed Track" {
		t.Errorf("fallback songs = %+v, want most played first", songs)
	}
}

func TestGetTopSongsHandler_FallsBackWhenDeezerHasNoMatch(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedInfoArtist(t, queries, "Seed Artist", "Seed Track")
	client, _ := newInfoDeezer(t, "Unknown Song")
	h := &Handler{Queries: queries, ExternalInfo: true, Deezer: client}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getTopSongs?u=alice&artist=Seed%20Artist&f=json")
	rec := httptest.NewRecorder()
	h.GetTopSongsHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Response struct {
			TopSongs testSongs `json:"topSongs"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding top songs: %v", err)
	}
	if songs := payload.Response.TopSongs.Song; len(songs) != 1 || songs[0].Title != "Seed Track" {
		t.Errorf("songs = %+v, want local fallback", songs)
	}
}

func TestGetTopSongsHandler_UnknownArtistIsEmpty(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getTopSongs?u=alice&artist=Nobody&f=json")
	rec := httptest.NewRecorder()
	h.GetTopSongsHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"topSongs"`) {
		t.Errorf("response has no topSongs: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.GetTopSongsHandler(rec, handlerRequest(t, queries, http.MethodGet, "/rest/getTopSongs?u=alice"))
	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestGetTopSongsHandler_NotAuthorized(t *testing.T) {
	queries := testQueries(t)
	h := &Handler{Queries: queries}
	req := httptest.NewRequest(http.MethodGet, "/rest/getTopSongs?artist=Seed%20Artist", nil)
	rec := httptest.NewRecorder()
	h.GetTopSongsHandler(rec, req)
	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}
