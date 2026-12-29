package subsonic

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/ingest"
	"github.com/raloonsoc/sonora/internal/rest"
	"github.com/raloonsoc/sonora/internal/source"
	"github.com/raloonsoc/sonora/internal/streaming"
)

type fakeSource struct {
	results  string
	jobState string
	file     []byte
	searches atomic.Int32
	jobs     atomic.Int32
}

func (f *fakeSource) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer secret" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /search":
		f.searches.Add(1)
		_, _ = w.Write([]byte(f.results))
	case "POST /jobs":
		f.jobs.Add(1)
		_, _ = w.Write([]byte(`{"job_id":"job 1"}`))
	case "GET /jobs/job 1":
		_, _ = w.Write([]byte(f.jobState))
	case "GET /jobs/job 1/file":
		_, _ = w.Write(f.file)
	default:
		http.NotFound(w, r)
	}
}

type externalFixture struct {
	source  *fakeSource
	queries *sqlc.Queries
	library string
	router  http.Handler
}

func newExternalFixture(t *testing.T) *externalFixture {
	t.Helper()
	queries := testQueries(t)

	audio := filepath.Join(t.TempDir(), "tone.flac")
	if output, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=d=2", audio).CombinedOutput(); err != nil {
		t.Fatalf("encoding audio: %v\n%s", err, output)
	}
	file, err := os.ReadFile(audio)
	if err != nil {
		t.Fatal(err)
	}

	fake := &fakeSource{
		// A new source id per test: the external_songs table is not truncated.
		results:  `{"results":[{"id":"` + t.Name() + time.Now().String() + `","artist":"aespa","title":"Tone","album":"Tones","duration":2,"format":"flac"}]}`,
		jobState: `{"state":"done"}`,
		file:     file,
	}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	client, err := source.NewClient(server.URL, "secret")
	if err != nil {
		t.Fatal(err)
	}
	library, covers := t.TempDir(), t.TempDir()
	importer, err := source.NewImporter(client, queries, library, func(ctx context.Context, path string) error {
		return ingest.ProcessFile(ctx, path, queries, covers)
	})
	if err != nil {
		t.Fatal(err)
	}
	go importer.Run(t.Context())

	h := &Handler{Queries: queries, Importer: importer, SecretKey: testSecretKey}
	return &externalFixture{
		source:  fake,
		queries: queries,
		library: library,
		router:  SubsonicAuthMiddleware(queries, testSecretKey, NewRouter(h, &streaming.Handler{Queries: queries, TranscodeCacheDir: t.TempDir()})),
	}
}

func (f *externalFixture) get(t *testing.T, endpoint, user string, params url.Values) *httptest.ResponseRecorder {
	t.Helper()
	if params == nil {
		params = url.Values{}
	}
	params.Set("u", user)
	params.Set("p", "pw")
	params.Set("f", "json")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/rest/"+endpoint+"?"+params.Encode(), nil))
	return rec
}

func (f *externalFixture) search(t *testing.T, user, query string) []songEntry {
	t.Helper()
	rec := f.get(t, "search3", user, url.Values{"query": {query}})
	var payload struct {
		Response struct {
			Status string `json:"status"`
			Result struct {
				Song []songEntry `json:"song"`
			} `json:"searchResult3"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload.Response.Status != "ok" {
		t.Fatalf("search failed: %v\n%s", err, rec.Body.String())
	}
	return payload.Response.Result.Song
}

func TestExternalSong_SearchThenPlayKeepsTheSameID(t *testing.T) {
	f := newExternalFixture(t)
	admin := seedAdmin(t, f.queries, "admin", "pw")

	songs := f.search(t, "admin", "aespa")
	if len(songs) != 1 || songs[0].Title != "Tone" || songs[0].Artist != "aespa" || songs[0].ContentType != "audio/flac" {
		t.Fatalf("songs = %+v, want the song from the source", songs)
	}
	id := songs[0].ID
	if f.source.jobs.Load() != 0 {
		t.Error("searching started a download")
	}
	if rec := f.get(t, "getSong", "admin", url.Values{"id": {id}}); !strings.Contains(rec.Body.String(), `"Tone"`) {
		t.Errorf("getSong does not know the song: %s", rec.Body.String())
	}
	f.get(t, "star", "admin", url.Values{"id": {id}})

	rec := f.get(t, "stream", "admin", url.Values{"id": {id}})
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "audio/flac" || !strings.HasPrefix(rec.Body.String(), "fLaC") {
		t.Fatalf("stream = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	uuid, _ := parseUUID(id)
	track, err := f.queries.GetTrack(t.Context(), uuid)
	if err != nil {
		t.Fatalf("the track did not keep the id from the search: %v", err)
	}
	if want := filepath.Join(f.library, "aespa", "Tones", "Tone.flac"); track.Path != want {
		t.Errorf("path = %q, want %q", track.Path, want)
	}
	if starred, err := f.queries.ListStarredTrackIDs(t.Context(), admin.ID); err != nil || len(starred) != 1 || starred[0] != uuid {
		t.Errorf("starred = %v (%v), want the imported song", starred, err)
	}

	f.get(t, "stream", "admin", url.Values{"id": {id}})
	if got := f.source.jobs.Load(); got != 1 {
		t.Errorf("downloads = %d, want 1", got)
	}
	if songs := f.search(t, "admin", "aespa"); len(songs) != 1 || songs[0].AlbumID == "" {
		t.Errorf("songs after importing = %+v, want only the library's", songs)
	}
	assertNoStagedFiles(t, f.library)
}

func TestExternalSong_JSONOmitsEmptyIDs(t *testing.T) {
	f := newExternalFixture(t)
	seedAdmin(t, f.queries, "admin", "pw")

	rec := f.get(t, "search3", "admin", url.Values{"query": {"aespa"}})
	var payload struct {
		Response struct {
			Result struct {
				Song []map[string]any `json:"song"`
			} `json:"searchResult3"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshaling search3: %v", err)
	}
	if len(payload.Response.Result.Song) != 1 {
		t.Fatalf("got %d songs, want 1", len(payload.Response.Result.Song))
	}
	song := payload.Response.Result.Song[0]
	for _, field := range []string{"albumId", "artistId", "coverArt", "parent"} {
		if _, present := song[field]; present {
			t.Errorf("external song JSON should omit %q when empty, got %v", field, song[field])
		}
	}
}

func TestExternalSong_ServesCoverArtBeforeImport(t *testing.T) {
	f := newExternalFixture(t)
	seedAdmin(t, f.queries, "admin", "pw")
	seedUser(t, f.queries, "alice", "pw")
	f.source.results = `{"results":[{"id":"cover-` + time.Now().String() + `","artist":"aespa","title":"WDA","album":"Single","duration":180,"format":"opus","cover_url":"https://example.com/art.jpg"}]}`

	songs := f.search(t, "admin", "wda")
	if len(songs) != 1 || songs[0].CoverArt != songs[0].ID {
		t.Fatalf("songs = %+v, want coverArt equal to song id", songs)
	}

	rec := f.get(t, "getCoverArt", "admin", url.Values{"id": {songs[0].CoverArt}})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://example.com/art.jpg" {
		t.Errorf("getCoverArt = %d %q, want 302 to cover_url", rec.Code, rec.Header().Get("Location"))
	}

	// Users without uploadRole cannot probe external cover art.
	assertErrorResponse(t, f.get(t, "getCoverArt", "alice", url.Values{"id": {songs[0].CoverArt}}), rest.CodeDataNotFound)
}

func TestExternalSong_ImportsAgainAfterTheFileIsDeleted(t *testing.T) {
	f := newExternalFixture(t)
	seedAdmin(t, f.queries, "admin", "pw")
	id := f.search(t, "admin", "aespa")[0].ID
	f.get(t, "stream", "admin", url.Values{"id": {id}})

	uuid, _ := parseUUID(id)
	track, err := f.queries.GetTrack(t.Context(), uuid)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(track.Path); err != nil {
		t.Fatal(err)
	}
	if err := f.queries.DeleteTrack(t.Context(), uuid); err != nil {
		t.Fatal(err)
	}

	rec := f.get(t, "stream", "admin", url.Values{"id": {id}})
	if !strings.HasPrefix(rec.Body.String(), "fLaC") || f.source.jobs.Load() != 2 {
		t.Errorf("song was not fetched again: %d downloads, %.200s", f.source.jobs.Load(), rec.Body.String())
	}
}

func TestExternalSong_NeedsUploadRole(t *testing.T) {
	f := newExternalFixture(t)
	seedAdmin(t, f.queries, "admin", "pw")
	seedUser(t, f.queries, "alice", "pw")
	id := f.search(t, "admin", "aespa")[0].ID

	if songs := f.search(t, "alice", "aespa"); len(songs) != 0 {
		t.Errorf("songs = %+v, want none without the upload role", songs)
	}
	assertErrorResponse(t, f.get(t, "stream", "alice", url.Values{"id": {id}}), rest.CodeDataNotFound)
	assertErrorResponse(t, f.get(t, "getSong", "alice", url.Values{"id": {id}}), rest.CodeDataNotFound)
	if f.source.jobs.Load() != 0 {
		t.Error("a user without the role started a download")
	}

	f.get(t, "updateUser", "admin", url.Values{"username": {"alice"}, "uploadRole": {"true"}})
	if rec := f.get(t, "getUser", "alice", url.Values{"username": {"alice"}}); !strings.Contains(rec.Body.String(), `"uploadRole":true`) {
		t.Errorf("uploadRole was not granted: %s", rec.Body.String())
	}
	if songs := f.search(t, "alice", "aespa"); len(songs) != 1 {
		t.Errorf("songs = %d, want 1 with the upload role", len(songs))
	}
}

func TestExternalSong_LibrarySyncDoesNotAskTheSource(t *testing.T) {
	f := newExternalFixture(t)
	seedAdmin(t, f.queries, "admin", "pw")
	for _, query := range []string{"", `""`, "a"} {
		f.search(t, "admin", query)
	}
	if got := f.source.searches.Load(); got != 0 {
		t.Errorf("source searches = %d, want 0", got)
	}
}

func TestExternalSong_BrokenSourceStillReturnsLibrary(t *testing.T) {
	f := newExternalFixture(t)
	seedAdmin(t, f.queries, "admin", "pw")
	f.source.results = "<html>"
	if songs := f.search(t, "admin", "aespa"); len(songs) != 0 {
		t.Errorf("songs = %+v, want none", songs)
	}
}

func TestExternalSong_FailedJobAnswersWithAnError(t *testing.T) {
	f := newExternalFixture(t)
	seedAdmin(t, f.queries, "admin", "pw")
	id := f.search(t, "admin", "aespa")[0].ID

	f.source.jobState = `{"state":"failed","error":"gone"}`
	assertErrorResponse(t, f.get(t, "stream", "admin", url.Values{"id": {id}}), rest.CodeDataNotFound)

	f.source.jobState = `{"state":"done"}`
	f.source.file = []byte("<html>not audio</html>")
	assertErrorResponse(t, f.get(t, "stream", "admin", url.Values{"id": {id}}), rest.CodeDataNotFound)
	assertNoStagedFiles(t, f.library)
}

func TestStream_UnknownTrackWithoutSource(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	f := &externalFixture{router: SubsonicAuthMiddleware(queries, testSecretKey, NewRouter(&Handler{Queries: queries, SecretKey: testSecretKey}, &streaming.Handler{Queries: queries}))}
	assertErrorResponse(t, f.get(t, "stream", "admin", url.Values{"id": {"00000000-0000-0000-0000-000000000001"}}), rest.CodeDataNotFound)
}

func assertNoStagedFiles(t *testing.T, library string) {
	t.Helper()
	err := filepath.WalkDir(library, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".part") {
			t.Errorf("unfinished file left behind: %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
