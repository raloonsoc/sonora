package ingest

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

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
}

// ScanStatus is the watcher state Subsonic clients poll through
// getScanStatus. It is shared by the watcher goroutine and request handlers,
// so every access is guarded by the mutex.
type ScanStatus struct {
	mu       sync.RWMutex
	scanning bool
	count    int
}

func NewScanStatus() *ScanStatus {
	return &ScanStatus{}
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

	paths, err := queries.ListTrackPaths(ctx)
	if err != nil {
		return fmt.Errorf("ingest: listing track paths %s: %w", path, err)
	}
	pathRoute := make(map[string]bool, len(paths))
	for _, p := range paths {
		pathRoute[p] = true
	}

	status.SetCount(0)
	scanned := 0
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
		scanned++
		status.SetCount(scanned)
		if pathRoute[p] {
			return nil //exists in db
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
		slog.Error("ingest: walking library path failed", "path", path, "error", err)
	}
	return nil
}
