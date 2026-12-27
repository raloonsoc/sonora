package ingest

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

var audioExtensions = map[string]bool{
	".flac": true,
	".mp3":  true,
	".m4a":  true,
	".aac":  true,
	".opus": true,
	".ogg":  true,
	".wav":  true,
	".mka":  true,
	".mp4":  true,
}

type skippedFile struct {
	modTime int64
	size    int64
}

// ScanStatus is the watcher state Subsonic clients poll through
// getScanStatus. It is shared by the watcher goroutine and request handlers,
// so every access is guarded by the mutex.
type ScanStatus struct {
	mu            sync.RWMutex
	scanning      bool
	count         int
	skippedVideos map[string]skippedFile
}

func NewScanStatus() *ScanStatus {
	return &ScanStatus{}
}

func (s *ScanStatus) MarkVideoSkipped(path string, modTime, size int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.skippedVideos == nil {
		s.skippedVideos = make(map[string]skippedFile)
	}
	s.skippedVideos[path] = skippedFile{modTime: modTime, size: size}
}

func (s *ScanStatus) isVideoSkipped(path string, modTime, size int64) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recorded, ok := s.skippedVideos[path]
	if !ok {
		return false
	}
	if recorded.modTime == modTime && recorded.size == size {
		return true
	}
	delete(s.skippedVideos, path)
	return false
}

func (s *ScanStatus) hasSkippedVideo(path string) bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	_, ok := s.skippedVideos[path]
	s.mu.RUnlock()
	return ok
}

func (s *ScanStatus) pruneSkippedVideos(seen map[string]bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for p := range s.skippedVideos {
		if !seen[p] {
			delete(s.skippedVideos, p)
		}
	}
}

func (s *ScanStatus) Status() (scanning bool, count int) {
	if s == nil {
		return false, 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.scanning, s.count
}

func (s *ScanStatus) SetScanning(scanning bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scanning = scanning
}

func (s *ScanStatus) SetCount(count int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count = count
}

// WatchLibrary polls the library at interval and also scans immediately when
// trigger receives a value, which is how startScan reaches the watcher. The
// trigger channel is optional; a nil channel simply disables manual scans.
func WatchLibrary(ctx context.Context, path string, interval time.Duration, queries *sqlc.Queries, processed chan<- string, trigger <-chan struct{}, status *ScanStatus) error {
	if paths, err := queries.ListTrackPaths(ctx); err != nil {
		slog.Warn("ingest: loading initial track count failed", "error", err)
	} else {
		status.SetCount(len(paths))
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		case <-trigger:
		}

		if err := scanLibrary(ctx, path, queries, processed, status); err != nil {
			// A cancelled context is a clean shutdown, not a failure.
			if ctx.Err() != nil {
				return nil
			}
			// A transient database error must not stop future scans.
			slog.Error("ingest: scanning library failed", "path", path, "error", err)
		}
	}
}

func scanLibrary(ctx context.Context, path string, queries *sqlc.Queries, processed chan<- string, status *ScanStatus) error {
	status.SetScanning(true)
	defer status.SetScanning(false)

	tracks, err := queries.ListTracksForScan(ctx)
	if err != nil {
		return fmt.Errorf("ingest: listing tracks %s: %w", path, err)
	}
	known := make(map[string]sqlc.ListTracksForScanRow, len(tracks))
	paths := make([]string, len(tracks))
	for i, tr := range tracks {
		known[tr.Path] = tr
		paths[i] = tr.Path
	}

	status.SetCount(0)
	scanned := 0
	seen := make(map[string]bool, len(paths))
	seenWalked := make(map[string]bool)
	if err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil //ignore folders
		}
		if !audioExtensions[filepath.Ext(p)] {
			return nil //not valid filetype
		}
		seenWalked[p] = true
		if status.hasSkippedVideo(p) {
			info, err := os.Stat(p)
			if err != nil {
				slog.Warn("ingest: statting skipped video file failed", "path", p, "error", err)
				return nil
			}
			if status.isVideoSkipped(p, info.ModTime().UnixNano(), info.Size()) {
				return nil
			}
		}
		scanned++
		seen[p] = true
		status.SetCount(scanned)
		if row, exists := known[p]; exists {
			// os.Stat follows symlinks so changes to symlink targets are detected.
			info, err := os.Stat(p)
			if err != nil {
				slog.Warn("ingest: statting track failed", "path", p, "error", err)
				return nil
			}
			modTime := info.ModTime().UnixNano()
			size := info.Size()
			if !row.FileModTime.Valid && row.SizeBytes == size {
				// Record the baseline mtime for pre-migration rows without
				// forcing a full library re-ingest on upgrade.
				if err := queries.SetTrackFileModTime(ctx, sqlc.SetTrackFileModTimeParams{
					Path:        p,
					FileModTime: pgtype.Int8{Int64: modTime, Valid: true},
				}); err != nil {
					slog.Warn("ingest: recording baseline mod time failed", "path", p, "error", err)
				}
				return nil
			}
			if row.FileModTime.Valid && row.FileModTime.Int64 == modTime && row.SizeBytes == size {
				return nil
			}
		}
		// Respect cancellation here too: an unread channel would
		// otherwise block this walk forever.
		select {
		case processed <- p:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		// A partial walk can't tell deleted files from unvisited ones.
		slog.Error("ingest: walking library path failed", "path", path, "error", err)
		return nil
	}

	status.pruneSkippedVideos(seenWalked)

	if scanned == 0 {
		// An empty library almost always means an unmounted or unreachable
		// volume, not that every file was deleted; pruning would wipe the
		// whole database.
		if len(paths) > 0 {
			slog.Warn("ingest: library is empty, skipping removal of missing tracks", "path", path)
		}
		return nil
	}

	return pruneMissingTracks(ctx, path, paths, seen, queries)
}

func pruneMissingTracks(ctx context.Context, root string, paths []string, seen map[string]bool, queries *sqlc.Queries) error {
	var albumIDs []pgtype.UUID
	for _, p := range paths {
		if seen[p] || !isWithin(root, p) {
			continue
		}
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		albumID, err := queries.DeleteTrackByPath(ctx, p)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("ingest: removing missing track %s: %w", p, err)
		}
		albumIDs = append(albumIDs, albumID)
	}

	if len(albumIDs) == 0 {
		return nil
	}
	if err := queries.DeleteAlbumsWithoutTracks(ctx, albumIDs); err != nil {
		return fmt.Errorf("ingest: removing empty albums: %w", err)
	}
	slog.Info("ingest: removed tracks whose files no longer exist", "count", len(albumIDs))
	return nil
}

func isWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
