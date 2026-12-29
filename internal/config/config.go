package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
)

type Config struct {
	HTTPAddr string
	LogLevel string

	// PublicURL is the externally visible base URL used in share links. When
	// empty, links are derived from the incoming request.
	PublicURL string

	DatabaseURL string
	SecretKey   string

	LibraryPath string

	IngestPollIntervalSeconds int

	TranscodeCachePath string
	TranscodeWorkers   int

	CoverArtDir string

	S3Endpoint  string
	S3Bucket    string
	S3AccessKey string
	S3SecretKey string

	LyricsLRCLIBFallback bool

	ArtistImages bool
	ExternalInfo bool

	// SourceURL is the user's own external source. Empty disables imports.
	SourceURL   string
	SourceToken string
}

func getEnvOrDefault(key string, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvOrDefaultInt(key string, fallback int) (int, error) {
	if v := os.Getenv(key); v != "" {
		valueInt, err := strconv.Atoi(v)
		if err != nil {
			return fallback, err
		}
		return valueInt, nil
	}
	return fallback, nil
}

func getEnvOrDefaultBool(key string, fallback bool) (bool, error) {
	if v := os.Getenv(key); v != "" {
		valueBool, err := strconv.ParseBool(v)
		if err != nil {
			return fallback, err
		}
		return valueBool, nil
	}
	return fallback, nil
}

func requireEnv(key string) (string, error) {
	if v := os.Getenv(key); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("config: required environment variable %s is not set", key)
}

func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:           getEnvOrDefault("SONORA_HTTP_ADDR", ":4533"),
		LogLevel:           getEnvOrDefault("SONORA_LOG_LEVEL", "info"),
		PublicURL:          getEnvOrDefault("SONORA_PUBLIC_URL", ""),
		LibraryPath:        getEnvOrDefault("SONORA_LIBRARY_PATH", "/music"),
		TranscodeCachePath: getEnvOrDefault("SONORA_TRANSCODE_CACHE_PATH", "/cache"),
		CoverArtDir:        getEnvOrDefault("SONORA_COVER_ART_DIR", "/cache/covers"),
		S3Endpoint:         getEnvOrDefault("SONORA_S3_ENDPOINT", ""),
		S3Bucket:           getEnvOrDefault("SONORA_S3_BUCKET", ""),
		S3AccessKey:        getEnvOrDefault("SONORA_S3_ACCESS_KEY", ""),
		S3SecretKey:        getEnvOrDefault("SONORA_S3_SECRET_KEY", ""),
		SourceURL:          getEnvOrDefault("SONORA_SOURCE_URL", ""),
		SourceToken:        getEnvOrDefault("SONORA_SOURCE_TOKEN", ""),
	}

	var err error

	cfg.DatabaseURL, err = requireEnv("SONORA_DATABASE_URL")
	if err != nil {
		return Config{}, err
	}

	// SONORA_JWT_SECRET is the old name, kept so existing deployments keep
	// decrypting the Subsonic passwords stored under that key.
	cfg.SecretKey = os.Getenv("SONORA_SECRET_KEY")
	if cfg.SecretKey == "" {
		cfg.SecretKey = os.Getenv("SONORA_JWT_SECRET")
	}
	if cfg.SecretKey == "" {
		return Config{}, fmt.Errorf("config: required environment variable SONORA_SECRET_KEY is not set")
	}

	cfg.IngestPollIntervalSeconds, err = getEnvOrDefaultInt("SONORA_INGEST_POLL_INTERVAL_SECONDS", 30)
	if err != nil {
		return Config{}, err
	}

	cfg.TranscodeWorkers, err = getEnvOrDefaultInt("SONORA_TRANSCODE_WORKERS", 2)
	if err != nil {
		return Config{}, err
	}

	cfg.LyricsLRCLIBFallback, err = getEnvOrDefaultBool("SONORA_LYRICS_LRCLIB_FALLBACK", true)
	if err != nil {
		return Config{}, err
	}

	cfg.ArtistImages, err = getEnvOrDefaultBool("SONORA_ARTIST_IMAGES", true)
	if err != nil {
		return Config{}, err
	}

	cfg.ExternalInfo, err = getEnvOrDefaultBool("SONORA_EXTERNAL_INFO", true)
	if err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// ParseLogLevel parses the SONORA_LOG_LEVEL values documented in the README.
// Callers warn and fall back to info on error, since a typo in verbosity
// should not prevent startup; the returned level is info in that case.
func ParseLogLevel(value string) (slog.Level, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(value)); err != nil {
		return slog.LevelInfo, fmt.Errorf("config: invalid log level %q: %w", value, err)
	}
	return level, nil
}
