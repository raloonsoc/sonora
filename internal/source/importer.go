package source

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/ingest"
)

const (
	workers         = 4
	importTimeout   = 15 * time.Minute
	maxPollFailures = 5
	maxNameBytes    = 120

	// searchTimeout keeps a slow source from holding back library results.
	searchTimeout     = 4 * time.Second
	durationTolerance = 3 // seconds
	maxSourceIDBytes  = 1024
	maxCoverURLBytes  = 2048

	// stagingDir sits inside the library so the finished file can be renamed
	// into place atomically. The watcher ignores it: nothing in it has an
	// audio extension.
	stagingDir    = ".sonora-incoming"
	partExtension = ".part"
)

// Failure is why a song could not be imported, worded for the person waiting.
// Any other error is logged and reported generically, since it can carry
// internal paths and addresses.
type Failure string

func (f Failure) Error() string { return string(f) }

// Importer brings requested songs into the library. Pending songs live
// in the database, so they survive a restart.
type Importer struct {
	client  *Client
	queries *sqlc.Queries
	library string
	staging string
	ingest  func(ctx context.Context, path string) error

	wake         chan struct{}
	pollInterval time.Duration
	placeMu      sync.Mutex
}

// NewImporter prepares the staging directory, which also proves the library
// is writable.
func NewImporter(client *Client, queries *sqlc.Queries, library string, ingestFile func(ctx context.Context, path string) error) (*Importer, error) {
	staging := filepath.Join(library, stagingDir)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return nil, fmt.Errorf("source: importing needs a writable library: %w", err)
	}
	probe, err := os.CreateTemp(staging, "probe-*"+partExtension)
	if err != nil {
		return nil, fmt.Errorf("source: importing needs a writable library: %w", err)
	}
	_ = probe.Close()

	leftovers, err := filepath.Glob(filepath.Join(staging, "*"+partExtension))
	if err != nil {
		return nil, fmt.Errorf("source: listing unfinished downloads: %w", err)
	}
	for _, path := range leftovers {
		if err := os.Remove(path); err != nil {
			slog.Warn("source: removing unfinished download failed", "path", path, "error", err)
		}
	}

	return &Importer{
		client:       client,
		queries:      queries,
		library:      library,
		staging:      staging,
		ingest:       ingestFile,
		wake:         make(chan struct{}, workers),
		pollInterval: 200 * time.Millisecond,
	}, nil
}

// Search asks the source for songs and returns those the library lacks. Each
// one already has the id its track will have once imported.
func (i *Importer) Search(ctx context.Context, text string, limit int) ([]sqlc.ExternalSong, error) {
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()

	results, err := i.client.search(ctx, text)
	if err != nil {
		return nil, err
	}
	results, err = i.withoutOwned(ctx, results)
	if err != nil {
		return nil, err
	}

	songs := make([]sqlc.ExternalSong, 0, min(limit, len(results)))
	ids := make([]pgtype.UUID, 0, cap(songs))
	seen := make(map[string]bool, cap(songs))
	for _, r := range results {
		if len(songs) == limit {
			break
		}
		if seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		song, err := i.queries.UpsertExternalSong(ctx, sqlc.UpsertExternalSongParams{
			SourceID:        r.ID,
			Artist:          r.Artist,
			Title:           r.Title,
			Album:           r.Album,
			DurationSeconds: int32(min(max(r.Duration, 0), math.MaxInt32)),
			Format:          r.Format,
			BitRate:         int32(min(max(r.BitRate, 0), math.MaxInt32)),
			CoverUrl:        validCoverURL(r.CoverURL),
		})
		if err != nil {
			return nil, fmt.Errorf("source: storing search result: %w", err)
		}
		songs = append(songs, song)
		ids = append(ids, song.ID)
	}

	// Tags inside an imported file can differ from what the source announced,
	// so songs that were already imported are also recognized by id.
	imported, err := i.queries.ListTracksByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("source: looking up imported songs: %w", err)
	}
	owned := make(map[pgtype.UUID]bool, len(imported))
	for _, track := range imported {
		owned[track.ID] = true
	}
	return slices.DeleteFunc(songs, func(s sqlc.ExternalSong) bool { return owned[s.ID] }), nil
}

// withoutOwned drops unusable results and songs already in the library: same
// title, a shared artist and a similar length, which keeps live versions and
// remixes apart.
func (i *Importer) withoutOwned(ctx context.Context, results []result) ([]result, error) {
	usable := make([]result, 0, len(results))
	titles := make([]string, 0, len(results))
	for _, r := range results {
		for _, field := range []*string{&r.ID, &r.Artist, &r.Title, &r.Album, &r.Format, &r.CoverURL} {
			// PostgreSQL rejects NUL in text.
			*field = strings.TrimSpace(strings.ReplaceAll(*field, "\x00", ""))
		}
		if r.ID == "" || len(r.ID) > maxSourceIDBytes || r.Artist == "" || r.Title == "" {
			continue
		}
		usable = append(usable, r)
		titles = append(titles, strings.ToLower(r.Title))
	}

	rows, err := i.queries.ListTracksByLowerTitles(ctx, titles)
	if err != nil {
		return nil, fmt.Errorf("source: matching results with the library: %w", err)
	}
	return slices.DeleteFunc(usable, func(r result) bool {
		return slices.ContainsFunc(rows, func(row sqlc.ListTracksByLowerTitlesRow) bool {
			if !strings.EqualFold(row.Title, r.Title) {
				return false
			}
			difference := int(row.DurationSeconds) - r.Duration
			if r.Duration > 0 && (difference < -durationTolerance || difference > durationTolerance) {
				return false
			}
			return slices.ContainsFunc(ingest.SplitArtistNames(r.Artist), func(name string) bool {
				return strings.EqualFold(name, row.ArtistName)
			})
		})
	}), nil
}

// Song returns a song found in an earlier search.
func (i *Importer) Song(ctx context.Context, id pgtype.UUID) (sqlc.ExternalSong, error) {
	return i.queries.GetExternalSong(ctx, id)
}

// Import brings a song found in an earlier search into the library and waits
// for it. Cancelling ctx only stops the wait: the import goes on, so a client
// that gives up finds the song on its next attempt.
func (i *Importer) Import(ctx context.Context, id pgtype.UUID) error {
	if _, err := i.queries.GetExternalSong(ctx, id); err != nil {
		return err
	}
	if err := i.queries.QueueExternalSong(ctx, id); err != nil {
		return fmt.Errorf("source: queueing song: %w", err)
	}
	select {
	case i.wake <- struct{}{}:
	default:
	}

	ticker := time.NewTicker(i.pollInterval)
	defer ticker.Stop()
	for {
		song, err := i.queries.GetExternalSong(ctx, id)
		if err != nil {
			return err
		}
		switch song.State {
		case "ready":
			return nil
		case "failed":
			return Failure(song.Error)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Run imports requested songs until ctx is cancelled.
func (i *Importer) Run(ctx context.Context) {
	if err := i.queries.RequeueInterruptedExternalSongs(ctx); err != nil {
		slog.Error("source: requeueing interrupted imports failed", "error", err)
	}

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() { i.work(ctx) })
	}
	wg.Wait()
}

// Cleanup forgets search results nobody imported or starred.
func (i *Importer) Cleanup(ctx context.Context, maxAge time.Duration) error {
	return i.queries.DeleteStaleExternalSongs(ctx, pgtype.Timestamptz{Time: time.Now().Add(-maxAge), Valid: true})
}

func (i *Importer) work(ctx context.Context) {
	// The ticker only recovers songs left behind by a database error.
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		song, err := i.queries.ClaimNextExternalSong(ctx)
		if err == nil {
			i.process(ctx, song)
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Error("source: claiming next song failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-i.wake:
		case <-ticker.C:
		}
	}
}

func (i *Importer) process(ctx context.Context, song sqlc.ExternalSong) {
	started := time.Now()
	importCtx, cancel := context.WithTimeout(ctx, importTimeout)
	defer cancel()

	err := i.fetch(importCtx, song)
	if err == nil {
		err = i.queries.SetExternalSongReady(ctx, song.ID)
	}
	if err == nil {
		slog.Info("source: song imported", "id", song.ID.String(), "duration", time.Since(started))
		return
	}
	if ctx.Err() != nil {
		// Shutting down: the song is requeued on startup.
		return
	}

	slog.Error("source: import failed", "id", song.ID.String(), "error", err)
	message := "import failed"
	var failure Failure
	switch {
	case errors.As(err, &failure):
		message = failure.Error()
	case errors.Is(err, context.DeadlineExceeded):
		message = "the source took too long"
	case errors.Is(err, ingest.ErrVideoFile), errors.Is(err, ingest.ErrUnsupportedFormat):
		message = "the source did not return a supported audio file"
	}
	if err := i.queries.SetExternalSongFailed(ctx, sqlc.SetExternalSongFailedParams{ID: song.ID, Error: message}); err != nil {
		slog.Error("source: recording failed import", "id", song.ID.String(), "error", err)
	}
}

func (i *Importer) fetch(ctx context.Context, song sqlc.ExternalSong) error {
	path := song.Path
	// A restart between moving the file and ingesting it must not download
	// the song a second time.
	if path == "" || !fileExists(path) {
		staged := filepath.Join(i.staging, song.ID.String()+partExtension)
		defer func() { _ = os.Remove(staged) }()

		if err := i.download(ctx, song, staged); err != nil {
			return err
		}
		extension, tags, err := ingest.PrepareImport(ctx, staged, ingest.ImportTags{
			Artist: song.Artist,
			Title:  song.Title,
			Album:  song.Album,
		})
		if err != nil {
			return err
		}
		if path, err = i.place(ctx, song.ID, staged, extension, tags); err != nil {
			return err
		}
	}

	if err := i.ingest(ctx, path); err != nil {
		return err
	}
	if _, err := i.queries.GetTrack(ctx, song.ID); err != nil {
		return fmt.Errorf("source: looking up imported track: %w", err)
	}
	return nil
}

func (i *Importer) download(ctx context.Context, song sqlc.ExternalSong, staged string) error {
	jobID, err := i.client.startJob(ctx, song.SourceID)
	if err != nil {
		return err
	}
	if err := i.waitForJob(ctx, jobID); err != nil {
		return err
	}

	file, err := os.OpenFile(staged, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("source: creating download: %w", err)
	}
	err = i.client.download(ctx, jobID, file)
	if closeErr := file.Close(); err == nil && closeErr != nil {
		err = fmt.Errorf("source: closing download: %w", closeErr)
	}
	return err
}

func (i *Importer) waitForJob(ctx context.Context, jobID string) error {
	ticker := time.NewTicker(i.pollInterval)
	defer ticker.Stop()

	failures := 0
	for {
		status, err := i.client.job(ctx, jobID)
		if err != nil {
			failures++
			if failures >= maxPollFailures {
				return err
			}
		} else {
			failures = 0
			switch status.State {
			case jobDone:
				return nil
			case jobFailed:
				if status.Error == "" {
					return Failure("the source could not get this song")
				}
				return Failure("source: " + strings.ReplaceAll(status.Error, "\x00", ""))
			case jobQueued, jobRunning:
			default:
				return fmt.Errorf("source: unknown job state %q", status.State)
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// place moves a staged file to Artist/Album/Title inside the library without
// ever replacing a file that is already there.
func (i *Importer) place(ctx context.Context, songID pgtype.UUID, staged, extension string, tags ingest.ImportTags) (string, error) {
	dir := filepath.Join(i.library, safeName(tags.Artist), safeName(tags.Album))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("source: creating album folder: %w", err)
	}

	// Two workers may be placing songs with the same name.
	i.placeMu.Lock()
	defer i.placeMu.Unlock()

	name := safeName(tags.Title)
	path := filepath.Join(dir, name+extension)
	for n := 2; ; n++ {
		free, err := i.isFree(ctx, path)
		if err != nil {
			return "", err
		}
		if free {
			break
		}
		path = filepath.Join(dir, name+" ("+strconv.Itoa(n)+")"+extension)
	}
	// Recorded before the move so a restart knows where the file went.
	if err := i.queries.SetExternalSongPath(ctx, sqlc.SetExternalSongPathParams{ID: songID, Path: path}); err != nil {
		return "", fmt.Errorf("source: recording import path: %w", err)
	}
	if err := os.Rename(staged, path); err != nil {
		return "", fmt.Errorf("source: moving file into the library: %w", err)
	}
	return path, nil
}

// isFree also checks the database: a file deleted since the last scan still
// has a track row, and ingesting over it would inherit that track's id.
func (i *Importer) isFree(ctx context.Context, path string) (bool, error) {
	if fileExists(path) {
		return false, nil
	}
	_, err := i.queries.GetTrackByPath(ctx, path)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("source: checking library path: %w", err)
	}
	return false, nil
}

// fileExists treats any answer but "not found" as taken, so an unreadable
// file is never overwritten.
func validCoverURL(raw string) string {
	if raw == "" || len(raw) > maxCoverURLBytes {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}
	return raw
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// safeName turns a tag into a single path element. Tags come from the source,
// so they must not be able to leave the library or hide a file.
func safeName(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		if strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, value)
	value = strings.Trim(value, ". ")
	if len(value) > maxNameBytes {
		cut := maxNameBytes
		for !utf8.RuneStart(value[cut]) {
			cut--
		}
		value = strings.TrimRight(value[:cut], ". ")
	}
	if value == "" {
		return "Unknown"
	}
	return value
}
