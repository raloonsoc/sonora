package ingest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func extractCoverArt(sourcePath, destPath string) error {
	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".cover-*"+filepath.Ext(destPath))
	if err != nil {
		return fmt.Errorf("ingest: extracting cover art: %w", err)
	}
	tmpPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("ingest: extracting cover art: %w", err)
	}

	cmd := exec.Command("ffmpeg", "-y", "-i", sourcePath, "-an", "-vcodec", "copy", tmpPath)
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("ingest: extracting cover art: %w", err)
	}

	// CreateTemp uses 0600; keep covers readable outside the server's user.
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("ingest: extracting cover art: %w", err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("ingest: extracting cover art: %w", err)
	}
	return nil
}
