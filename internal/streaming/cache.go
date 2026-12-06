package streaming

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// CachePath keys the cache on the full encoding profile, not just the file
// extension, so a bitrate or sample-rate change can never reuse audio
// encoded with the previous settings.
func CachePath(cacheDir, trackID string, format TranscodeFormat) string {
	name := trackID + "-" + format.cacheKey() + "." + format.Extension
	return filepath.Join(cacheDir, name)
}

func CacheExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

type pathLock struct {
	mu   sync.Mutex
	refs int
}

var (
	pathLocksMu sync.Mutex
	pathLocks   = map[string]*pathLock{}
)

// lockForPath serializes work on one cache path and returns the release
// function. Entries are refcounted under pathLocksMu and only removed when
// the count drops to zero, so a waiter that already looked up the entry
// cannot be stranded by a holder deleting it.
func lockForPath(path string) func() {
	pathLocksMu.Lock()
	lock := pathLocks[path]
	if lock == nil {
		lock = &pathLock{}
		pathLocks[path] = lock
	}
	lock.refs++
	pathLocksMu.Unlock()

	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()

		pathLocksMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(pathLocks, path)
		}
		pathLocksMu.Unlock()
	}
}

func CleanupExpiredCache(cacheDir string, maxAge time.Duration) error {
	cutoff := time.Now().Add(-maxAge)
	return filepath.WalkDir(cacheDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			return os.Remove(path)
		}
		return nil
	})
}
