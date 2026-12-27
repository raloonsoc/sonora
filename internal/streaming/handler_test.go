package streaming

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

func assertStreamError(t *testing.T, rec *httptest.ResponseRecorder, wantCode int) {
	t.Helper()

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var payload struct {
		SubsonicResponse struct {
			Status string `json:"status"`
			Error  struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding error response: %v\nbody: %s", err, rec.Body.String())
	}
	if payload.SubsonicResponse.Status != "failed" {
		t.Errorf("status = %q, want %q", payload.SubsonicResponse.Status, "failed")
	}
	if payload.SubsonicResponse.Error.Code != wantCode {
		t.Errorf("error code = %d, want %d", payload.SubsonicResponse.Error.Code, wantCode)
	}
	if payload.SubsonicResponse.Error.Message == "" {
		t.Error("error message is empty")
	}
}

func newTestHandler(t *testing.T, trackPath string, sampleRate int32) (*Handler, string) {
	t.Helper()

	dbURL := os.Getenv("SONORA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("SONORA_TEST_DATABASE_URL not set, skipping test that needs postgres")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(ctx, "TRUNCATE tracks, albums, artists CASCADE"); err != nil {
		t.Fatalf("truncating tables: %v", err)
	}

	queries := sqlc.New(pool)

	artist, err := queries.CreateArtist(ctx, "Test Artist")
	if err != nil {
		t.Fatalf("creating test artist: %v", err)
	}

	album, err := queries.CreateAlbum(ctx, sqlc.CreateAlbumParams{
		Title:    "Test Album",
		ArtistID: artist.ID,
	})
	if err != nil {
		t.Fatalf("creating test album: %v", err)
	}

	track, err := queries.CreateTrack(ctx, sqlc.CreateTrackParams{
		Title:           "Test Song",
		AlbumID:         album.ID,
		ArtistID:        artist.ID,
		DurationSeconds: 2,
		Path:            trackPath,
		Format:          "flac",
		SampleRate:      sampleRate,
	})
	if err != nil {
		t.Fatalf("creating test track: %v", err)
	}

	h := &Handler{
		Queries:           queries,
		TranscodeCacheDir: t.TempDir(),
		TranscodeSem:      make(chan struct{}, 2),
	}
	return h, track.ID.String()
}

func testHandler(t *testing.T) (*Handler, string) {
	t.Helper()
	return newTestHandler(t, "../ingest/testdata/test.flac", 44100)
}

func testHiResHandler(t *testing.T) (*Handler, string) {
	t.Helper()
	return newTestHandler(t, "testdata/hires.flac", 96000)
}

func TestStreamHandler_MissingID(t *testing.T) {
	h, _ := testHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/stream?f=json", nil)
	rec := httptest.NewRecorder()

	h.StreamHandler(rec, req)

	assertStreamError(t, rec, rest.CodeMissingParameter)
}

func TestStreamHandler_InvalidID(t *testing.T) {
	h, _ := testHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/stream?id=not-a-uuid&f=json", nil)
	rec := httptest.NewRecorder()

	h.StreamHandler(rec, req)

	assertStreamError(t, rec, rest.CodeGeneric)
}

func TestStreamHandler_UnknownID(t *testing.T) {
	h, _ := testHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/stream?id=00000000-0000-0000-0000-000000000000&f=json", nil)
	rec := httptest.NewRecorder()

	h.StreamHandler(rec, req)

	assertStreamError(t, rec, rest.CodeDataNotFound)
}

func TestStreamHandler_FullFile(t *testing.T) {
	h, id := testHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/stream?id="+id, nil)
	rec := httptest.NewRecorder()

	h.StreamHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	original, err := os.ReadFile("../ingest/testdata/test.flac")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	if !bytes.Equal(rec.Body.Bytes(), original) {
		t.Errorf("body = %d bytes, want the %d-byte source file", rec.Body.Len(), len(original))
	}
}

func TestStreamHandler_RangeRequest(t *testing.T) {
	h, id := testHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/stream?id="+id, nil)
	req.Header.Set("Range", "bytes=0-9")
	rec := httptest.NewRecorder()

	h.StreamHandler(rec, req)

	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusPartialContent)
	}

	if got := rec.Header().Get("Content-Range"); got == "" {
		t.Error("Content-Range header is missing")
	}

	body, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatalf("reading body: %v", err)
	}
	if len(body) != 10 {
		t.Errorf("body length = %d, want 10", len(body))
	}
}

// A client that doesn't send the OpenSubsonic "format" param still gets
// Opus, the most fidelity per bit of the three formats Sonora offers.
func TestStreamHandler_TranscodeDefaultsToOpus(t *testing.T) {
	h, id := testHiResHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/stream?id="+id, nil)
	rec := httptest.NewRecorder()
	h.StreamHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "audio/opus" {
		t.Errorf("Content-Type = %q, want %q", got, "audio/opus")
	}
}

// Clients like Amperfy that can't play Opus need format=aac to produce a
// playable AAC stream, not silently keep serving Opus. Format names are
// case-insensitive.
func TestStreamHandler_TranscodeRespectsRequestedFormat(t *testing.T) {
	for format, wantContentType := range map[string]string{
		"aac": "audio/mp4",
		"AAC": "audio/mp4",
		"mp3": "audio/mpeg",
		"MP3": "audio/mpeg",
	} {
		t.Run(format, func(t *testing.T) {
			h, id := testHiResHandler(t)

			req := httptest.NewRequest(http.MethodGet, "/stream?id="+id+"&format="+format, nil)
			rec := httptest.NewRecorder()
			h.StreamHandler(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Type"); got != wantContentType {
				t.Errorf("Content-Type = %q, want %q", got, wantContentType)
			}
			if rec.Body.Len() == 0 {
				t.Error("body is empty")
			}
		})
	}
}

// format=raw (OpenSubsonic 1.9.0+) must disable transcoding entirely, even
// for a track that would otherwise be transcoded for exceeding 48kHz.
func TestStreamHandler_FormatRawDisablesTranscode(t *testing.T) {
	for _, format := range []string{"raw", "RAW"} {
		t.Run(format, func(t *testing.T) {
			h, id := testHiResHandler(t)

			req := httptest.NewRequest(http.MethodGet, "/stream?id="+id+"&format="+format, nil)
			rec := httptest.NewRecorder()
			h.StreamHandler(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}

			original, err := os.ReadFile("testdata/hires.flac")
			if err != nil {
				t.Fatalf("reading fixture: %v", err)
			}
			if !bytes.Equal(rec.Body.Bytes(), original) {
				t.Errorf("body = %d bytes, want the %d-byte source file", rec.Body.Len(), len(original))
			}
		})
	}
}

// An unrecognized format value must not error out the request — it falls
// back to the Opus default rather than rejecting playback outright.
func TestStreamHandler_UnknownFormatFallsBackToOpus(t *testing.T) {
	h, id := testHiResHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/stream?id="+id+"&format=nonsense", nil)
	rec := httptest.NewRecorder()
	h.StreamHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "audio/opus" {
		t.Errorf("Content-Type = %q, want %q", got, "audio/opus")
	}
}

// A track at or below 48kHz must passthrough regardless of the requested
// format — Sonora only transcodes when it has to.
func TestStreamHandler_PassthroughIgnoresFormatParam(t *testing.T) {
	h, id := testHandler(t) // 44.1kHz fixture

	req := httptest.NewRequest(http.MethodGet, "/stream?id="+id+"&format=aac", nil)
	rec := httptest.NewRecorder()
	h.StreamHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Content-Type"), "audio/flac"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}

	original, err := os.ReadFile("../ingest/testdata/test.flac")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	if !bytes.Equal(rec.Body.Bytes(), original) {
		t.Errorf("body = %d bytes, want the %d-byte source file", rec.Body.Len(), len(original))
	}
}

func TestDownloadHandler_MissingID(t *testing.T) {
	h, _ := testHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/download?f=json", nil)
	rec := httptest.NewRecorder()
	h.DownloadHandler(rec, req)

	assertStreamError(t, rec, rest.CodeMissingParameter)
}

func TestDownloadHandler_InvalidID(t *testing.T) {
	h, _ := testHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/download?id=not-a-uuid&f=json", nil)
	rec := httptest.NewRecorder()
	h.DownloadHandler(rec, req)

	assertStreamError(t, rec, rest.CodeGeneric)
}

func TestDownloadHandler_UnknownID(t *testing.T) {
	h, _ := testHandler(t)

	req := httptest.NewRequest(http.MethodGet,
		"/download?id=00000000-0000-0000-0000-000000000000&f=json", nil)
	rec := httptest.NewRecorder()
	h.DownloadHandler(rec, req)

	assertStreamError(t, rec, rest.CodeDataNotFound)
}

func TestDownloadHandler_ServesOriginalFile(t *testing.T) {
	h, id := testHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/download?id="+id, nil)
	rec := httptest.NewRecorder()
	h.DownloadHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Content-Type"), "audio/flac"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}

	original, err := os.ReadFile("../ingest/testdata/test.flac")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	if !bytes.Equal(rec.Body.Bytes(), original) {
		t.Errorf("body = %d bytes, want the %d-byte source file", rec.Body.Len(), len(original))
	}
}

func TestDownloadHandler_RangeRequest(t *testing.T) {
	h, id := testHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/download?id="+id, nil)
	req.Header.Set("Range", "bytes=0-9")
	rec := httptest.NewRecorder()
	h.DownloadHandler(rec, req)

	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusPartialContent)
	}
	if got := rec.Header().Get("Content-Range"); got == "" {
		t.Error("Content-Range header is missing")
	}
	if rec.Body.Len() != 10 {
		t.Errorf("body length = %d, want 10", rec.Body.Len())
	}
}

// Download always serves the source bytes, even when streaming would
// transcode the same track.
func TestDownloadHandler_NeverTranscodes(t *testing.T) {
	h, id := testHiResHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/download?id="+id, nil)
	rec := httptest.NewRecorder()
	h.DownloadHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	original, err := os.ReadFile("testdata/hires.flac")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	if !bytes.Equal(rec.Body.Bytes(), original) {
		t.Errorf("body = %d bytes, want the %d-byte source file", rec.Body.Len(), len(original))
	}
}

func TestStreamHandler_CallsOnStreamStart(t *testing.T) {
	h, id := testHandler(t)
	var tracked sqlc.Track
	h.OnStreamStart = func(_ *http.Request, track sqlc.Track) {
		tracked = track
	}

	req := httptest.NewRequest(http.MethodGet, "/stream?id="+id, nil)
	rec := httptest.NewRecorder()
	h.StreamHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if tracked.ID.String() != id {
		t.Errorf("OnStreamStart track = %s, want %s", tracked.ID.String(), id)
	}
}

func TestAcquireTranscodeSlotRespectsCancelledContext(t *testing.T) {
	h := &Handler{TranscodeSem: make(chan struct{}, 1)}
	h.TranscodeSem <- struct{}{}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, ok := h.acquireTranscodeSlot(ctx); ok {
		t.Error("acquired a slot with a cancelled context and a full semaphore")
	}
}

func TestAcquireTranscodeSlotWithoutSemaphore(t *testing.T) {
	h := &Handler{}

	release, ok := h.acquireTranscodeSlot(context.Background())
	if !ok {
		t.Fatal("acquireTranscodeSlot refused to run without a semaphore")
	}
	release()
}

func TestStreamHandler_TranscodeCacheInvalidatedWhenSourceChanges(t *testing.T) {
	srcDir := t.TempDir()
	srcPath := filepath.Join(srcDir, "track.flac")
	srcData, err := os.ReadFile("testdata/hires.flac")
	if err != nil {
		t.Fatalf("reading hires fixture: %v", err)
	}
	if err := os.WriteFile(srcPath, srcData, 0o644); err != nil {
		t.Fatalf("writing temp source: %v", err)
	}

	h, id := newTestHandler(t, srcPath, 96000)

	req1 := httptest.NewRequest(http.MethodGet, "/stream?id="+id+"&format=opus", nil)
	rec1 := httptest.NewRecorder()
	h.StreamHandler(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first stream status = %d, body = %s", rec1.Code, rec1.Body.String())
	}

	entries1, err := os.ReadDir(h.TranscodeCacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries1) != 1 {
		t.Fatalf("got %d cache files after first stream, want 1", len(entries1))
	}

	newTime := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(srcPath, newTime, newTime); err != nil {
		t.Fatal(err)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/stream?id="+id+"&format=opus", nil)
	rec2 := httptest.NewRecorder()
	h.StreamHandler(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second stream status = %d, body = %s", rec2.Code, rec2.Body.String())
	}

	entries2, err := os.ReadDir(h.TranscodeCacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries2) != 2 {
		t.Fatalf("got %d cache files after source mtime change, want 2 (cache should not be reused)", len(entries2))
	}
}
