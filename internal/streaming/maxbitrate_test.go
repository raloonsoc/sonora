package streaming

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

func TestParseMaxBitRate(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"", 0},
		{"0", 0},
		{"-64", 0},
		{"abc", 0},
		{"99999999999999999999999999", 0},
		{"128", 128},
		{" 96 ", 96},
	}
	for _, tc := range cases {
		if got := parseMaxBitRate(tc.raw); got != tc.want {
			t.Errorf("parseMaxBitRate(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

func TestEffectiveBitrateKbps(t *testing.T) {
	cases := []struct {
		name       string
		format     TranscodeFormat
		maxBitRate int
		want       int
	}{
		{"opus default when unlimited", formatOpus, 0, 128},
		{"opus capped below default", formatOpus, 64, 64},
		{"opus capped at default", formatOpus, 256, 128},
		{"opus floored to 32", formatOpus, 16, 32},
		{"aac default when unlimited", formatAAC, 0, 192},
		{"aac capped below default", formatAAC, 96, 96},
		{"aac capped at default", formatAAC, 320, 192},
		{"aac floored to 32", formatAAC, 16, 32},
		{"mp3 default when unlimited", formatMP3, 0, 192},
		{"mp3 rounds 100 down to 96", formatMP3, 100, 96},
		{"mp3 rounds 127 down to 112", formatMP3, 127, 112},
		{"mp3 keeps exact 128", formatMP3, 128, 128},
		{"mp3 rounds 35 down to 32", formatMP3, 35, 32},
		{"mp3 floored to 32", formatMP3, 16, 32},
		{"mp3 capped at default 192", formatMP3, 320, 192},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := effectiveBitrateKbps(tc.format, tc.maxBitRate); got != tc.want {
				t.Errorf("effectiveBitrateKbps(%s, %d) = %d, want %d", tc.format.Codec, tc.maxBitRate, got, tc.want)
			}
		})
	}
	if formatOpus.Bitrate != "128k" || formatAAC.Bitrate != "192k" || formatMP3.Bitrate != "192k" {
		t.Fatalf("package-level format vars mutated: opus=%s aac=%s mp3=%s", formatOpus.Bitrate, formatAAC.Bitrate, formatMP3.Bitrate)
	}
}

func TestShouldTranscode(t *testing.T) {
	cases := []struct {
		name        string
		track       sqlc.Track
		format      string
		maxBitRate  int
		wantTC      bool
		wantBitrate string
	}{
		{
			name:   "raw disables transcode even with maxBitRate and hi-res",
			track:  sqlc.Track{SampleRate: 96000, BitRate: 130136},
			format: "raw", maxBitRate: 64,
			wantTC: false,
		},
		{
			name:   "passthrough ignores format param without maxBitRate",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 130136},
			format: "aac", maxBitRate: 0,
			wantTC: false,
		},
		{
			name:   "maxBitRate below source transcodes",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 130136},
			format: "mp3", maxBitRate: 64,
			wantTC: true, wantBitrate: "64k",
		},
		{
			name:   "maxBitRate above source passes through",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 130136},
			format: "mp3", maxBitRate: 192,
			wantTC: false,
		},
		{
			name:   "limit above source but source above format default passes through",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 160000},
			format: "", maxBitRate: 256,
			wantTC: false,
		},
		{
			name:   "mp3 rate rounding does not affect passthrough",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 98000},
			format: "mp3", maxBitRate: 100,
			wantTC: false,
		},
		{
			name:   "sub-kbps overhead does not exceed the limit",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 128216},
			format: "opus", maxBitRate: 128,
			wantTC: false,
		},
		{
			name:   "huge maxBitRate does not overflow",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 900000},
			format: "", maxBitRate: math.MaxInt,
			wantTC: false,
		},
		{
			name:   "low bitrate source below 32k floor passes through",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 24000},
			format: "opus", maxBitRate: 16,
			wantTC: false,
		},
		{
			name:   "unknown bitrate estimated from size and duration within cap",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 0, SizeBytes: 32534, DurationSeconds: 2},
			format: "mp3", maxBitRate: 192,
			wantTC: false,
		},
		{
			name:   "unknown bitrate estimated from size and duration above cap",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 0, SizeBytes: 32534, DurationSeconds: 2},
			format: "mp3", maxBitRate: 64,
			wantTC: true, wantBitrate: "64k",
		},
		{
			name:   "completely unknown bitrate transcodes when maxBitRate set",
			track:  sqlc.Track{SampleRate: 44100, BitRate: 0, SizeBytes: 0, DurationSeconds: 2},
			format: "opus", maxBitRate: 192,
			wantTC: true, wantBitrate: "128k",
		},
		{
			name:   "hi-res with maxBitRate uses capped bitrate",
			track:  sqlc.Track{SampleRate: 96000, BitRate: 130136},
			format: "mp3", maxBitRate: 100,
			wantTC: true, wantBitrate: "96k",
		},
		{
			name:   "hi-res without maxBitRate uses default bitrate",
			track:  sqlc.Track{SampleRate: 96000, BitRate: 130136},
			format: "opus", maxBitRate: 0,
			wantTC: true, wantBitrate: "128k",
		},
		{
			name:   "hi-res 5.1 opus scales default bitrate",
			track:  sqlc.Track{SampleRate: 96000, Channels: 6, BitRate: 4000000},
			format: "opus", maxBitRate: 0,
			wantTC: true, wantBitrate: "256k",
		},
		{
			name:   "hi-res 5.1 aac scales default bitrate and respects cap",
			track:  sqlc.Track{SampleRate: 96000, Channels: 6, BitRate: 4000000},
			format: "aac", maxBitRate: 256,
			wantTC: true, wantBitrate: "256k",
		},
		{
			name:   "ac3 passes through even above 48kHz without maxBitRate",
			track:  sqlc.Track{Format: "ac3", SampleRate: 96000, Channels: 6, BitRate: 640000},
			format: "opus", maxBitRate: 0,
			wantTC: false,
		},
		{
			name:   "eac3 passes through even above 48kHz without maxBitRate",
			track:  sqlc.Track{Format: "eac3", SampleRate: 96000, Channels: 6, BitRate: 768000},
			format: "opus", maxBitRate: 0,
			wantTC: false,
		},
		{
			name:   "eac3 transcodes when maxBitRate forces it",
			track:  sqlc.Track{Format: "eac3", SampleRate: 48000, Channels: 6, BitRate: 768000},
			format: "opus", maxBitRate: 256,
			wantTC: true, wantBitrate: "256k",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotTC, gotFmt := shouldTranscode(tc.track, tc.format, tc.maxBitRate)
			if gotTC != tc.wantTC {
				t.Fatalf("shouldTranscode() = %v, want %v", gotTC, tc.wantTC)
			}
			if tc.wantTC && gotFmt.Bitrate != tc.wantBitrate {
				t.Errorf("format.Bitrate = %q, want %q", gotFmt.Bitrate, tc.wantBitrate)
			}
		})
	}
}

func TestCachePathDistinctPerBitrate(t *testing.T) {
	dir := t.TempDir()
	defaultPath := CachePath(dir, "track-1", formatOpus)

	_, unlimited := shouldTranscode(sqlc.Track{SampleRate: 96000}, "opus", 0)
	if got := CachePath(dir, "track-1", unlimited); got != defaultPath {
		t.Errorf("unlimited path = %s, want %s", got, defaultPath)
	}

	_, fmt96 := shouldTranscode(sqlc.Track{SampleRate: 96000}, "opus", 96)
	_, fmt64 := shouldTranscode(sqlc.Track{SampleRate: 96000}, "opus", 64)
	path96 := CachePath(dir, "track-1", fmt96)
	path64 := CachePath(dir, "track-1", fmt64)

	if path96 == defaultPath || path64 == defaultPath || path96 == path64 {
		t.Errorf("expected distinct paths: default=%s, 96=%s, 64=%s", defaultPath, path96, path64)
	}
}

func newTestHandlerWithBitrate(t *testing.T, trackPath string, sampleRate, bitRate int32, sizeBytes int64) (*Handler, string) {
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
		BitRate:         bitRate,
		SizeBytes:       sizeBytes,
	})
	if err != nil {
		t.Fatalf("creating test track: %v", err)
	}

	return &Handler{
		Queries:           queries,
		TranscodeCacheDir: t.TempDir(),
		TranscodeSem:      make(chan struct{}, 2),
	}, track.ID.String()
}

func probeBitRate(t *testing.T, data []byte, ext string) int {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probe."+ext)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("writing temp file for ffprobe: %v", err)
	}
	out, err := exec.Command(
		"ffprobe",
		"-v", "error",
		"-show_entries", "format=bit_rate",
		"-of", "csv=p=0",
		path,
	).Output()
	if err != nil {
		t.Fatalf("running ffprobe on %s: %v", path, err)
	}
	rate, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("parsing ffprobe bit_rate %q: %v", out, err)
	}
	return rate
}

func TestStreamHandler_MaxBitRateBelowSourceTranscodesAndHonoursCap(t *testing.T) {
	h, id := newTestHandlerWithBitrate(t, "../ingest/testdata/test.flac", 44100, 130136, 32534)

	req := httptest.NewRequest(http.MethodGet, "/stream?id="+id+"&format=mp3&maxBitRate=64", nil)
	rec := httptest.NewRecorder()
	h.StreamHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "audio/mpeg" {
		t.Fatalf("Content-Type = %q, want audio/mpeg", got)
	}
	bps := probeBitRate(t, rec.Body.Bytes(), "mp3")
	if bps < 56000 || bps > 72000 {
		t.Errorf("transcoded mp3 bit_rate = %d bps, want about 64000", bps)
	}
}

func TestStreamHandler_MaxBitRateAboveSourcePassthrough(t *testing.T) {
	h, id := newTestHandlerWithBitrate(t, "../ingest/testdata/test.flac", 44100, 130136, 32534)
	original, err := os.ReadFile("../ingest/testdata/test.flac")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}

	for _, query := range []string{
		"&format=mp3&maxBitRate=192",
		"&maxBitRate=192",
		"&maxBitRate=0",
		"",
		"&maxBitRate=invalid",
		"&maxBitRate=-64",
		"&maxBitRate=99999999999999999999999999",
		"&format=raw&maxBitRate=64",
	} {
		t.Run("q="+query, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/stream?id="+id+query, nil)
			rec := httptest.NewRecorder()
			h.StreamHandler(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			if !bytes.Equal(rec.Body.Bytes(), original) {
				t.Errorf("query %q: got %d bytes, want %d-byte original file", query, rec.Body.Len(), len(original))
			}
		})
	}
}

func TestStreamHandler_HiResWithMaxBitRateCapped(t *testing.T) {
	h, id := newTestHandlerWithBitrate(t, "testdata/hires.flac", 96000, 130136, 0)

	req := httptest.NewRequest(http.MethodGet, "/stream?id="+id+"&format=mp3&maxBitRate=64", nil)
	rec := httptest.NewRecorder()
	h.StreamHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "audio/mpeg" {
		t.Fatalf("Content-Type = %q, want audio/mpeg", got)
	}
	bps := probeBitRate(t, rec.Body.Bytes(), "mp3")
	if bps < 56000 || bps > 72000 {
		t.Errorf("transcoded hi-res mp3 bit_rate = %d bps, want about 64000", bps)
	}
}

func TestStreamHandler_UnknownBitRateWithMaxBitRateTranscodes(t *testing.T) {
	h, id := newTestHandlerWithBitrate(t, "../ingest/testdata/test.flac", 44100, 0, 0)

	req := httptest.NewRequest(http.MethodGet, "/stream?id="+id+"&format=opus&maxBitRate=96", nil)
	rec := httptest.NewRecorder()
	h.StreamHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "audio/opus" {
		t.Fatalf("Content-Type = %q, want audio/opus", got)
	}
}

func TestDownloadHandler_WithMaxBitRateServesOriginal(t *testing.T) {
	h, id := newTestHandlerWithBitrate(t, "../ingest/testdata/test.flac", 44100, 130136, 32534)
	original, err := os.ReadFile("../ingest/testdata/test.flac")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/download?id="+id+"&maxBitRate=64", nil)
	rec := httptest.NewRecorder()
	h.DownloadHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), original) {
		t.Errorf("body = %d bytes, want %d-byte original file", rec.Body.Len(), len(original))
	}
}

func TestTranscodeOpusHonoursCapOnTonalSource(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "sine.wav")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=1000:d=10", source).CombinedOutput(); err != nil {
		t.Fatalf("generating source: %v: %s", err, out)
	}
	// 160 is above the 128k default: the target stays at 128k, but the output
	// must still not overshoot the client's limit.
	for maxBitRate, target := range map[int]int{64: 64000, 160: 128000} {
		dest := filepath.Join(dir, strconv.Itoa(maxBitRate)+".opus")
		if err := Transcode(context.Background(), source, dest, formatOpus.withMaxBitRate(maxBitRate)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(dest)
		if err != nil {
			t.Fatal(err)
		}
		if bps := probeBitRate(t, data, "opus"); bps < target-8000 || bps > target+8000 {
			t.Errorf("maxBitRate=%d: opus bit_rate = %d bps, want about %d", maxBitRate, bps, target)
		}
	}
}
