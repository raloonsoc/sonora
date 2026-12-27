package lyrics

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

func Lookup(ctx context.Context, audioPath, artist, title, album string, durationSeconds int, lrclibFallback bool) ([]Line, error) {
	ext := filepath.Ext(audioPath)
	lrcPath := strings.TrimSuffix(audioPath, ext) + ".lrc"

	content, err := os.ReadFile(lrcPath)
	if err == nil {
		return Parse(string(content))
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	if !lrclibFallback {
		return nil, nil
	}
	return fetchFromLRCLIB(ctx, artist, title, album, durationSeconds)
}
