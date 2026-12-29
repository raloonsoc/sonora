package config

import (
	"log/slog"
	"testing"
)

func TestLoad_MissingRequiredVar(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "")
	t.Setenv("SONORA_JWT_SECRET", "")
	_, err := Load()
	if err == nil {
		t.Fatal("expected error when SONORA_SECRET_KEY is missing, got nil")
	}
}

func TestLoad_SecretKeyFallsBackToLegacyName(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "")
	t.Setenv("SONORA_JWT_SECRET", "legacy-secret")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.SecretKey != "legacy-secret" {
		t.Errorf("SecretKey = %q, want %q", cfg.SecretKey, "legacy-secret")
	}
}

func TestLoad_SecretKeyWinsOverLegacyName(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "new-secret")
	t.Setenv("SONORA_JWT_SECRET", "legacy-secret")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.SecretKey != "new-secret" {
		t.Errorf("SecretKey = %q, want %q", cfg.SecretKey, "new-secret")
	}
}

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "some-secret")

	t.Setenv("SONORA_HTTP_ADDR", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.HTTPAddr != ":4533" {
		t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, ":4533")
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "info")
	}
}

// LogLevel is parsed by ParseLogLevel, not here — Load() only has to hand
// back whatever string was configured, valid or not, so an invalid value is
// handled at startup instead of failing config loading outright.
func TestLoad_LogLevelPassesThroughRawValue(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "some-secret")
	t.Setenv("SONORA_LOG_LEVEL", "debug")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "debug")
	}
}

func TestLoad_ArtistImagesDefaultsToEnabled(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "some-secret")
	t.Setenv("SONORA_ARTIST_IMAGES", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.ArtistImages {
		t.Error("ArtistImages = false, want true by default")
	}
}

func TestLoad_ArtistImagesCanBeDisabled(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "some-secret")
	t.Setenv("SONORA_ARTIST_IMAGES", "false")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ArtistImages {
		t.Error("ArtistImages = true, want false when SONORA_ARTIST_IMAGES=false")
	}
}

func TestLoad_ExternalInfoDefaultsToEnabled(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "some-secret")
	t.Setenv("SONORA_EXTERNAL_INFO", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.ExternalInfo {
		t.Error("ExternalInfo = false, want true by default")
	}
}

func TestLoad_ExternalInfoCanBeDisabled(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "some-secret")
	t.Setenv("SONORA_EXTERNAL_INFO", "false")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ExternalInfo {
		t.Error("ExternalInfo = true, want false when SONORA_EXTERNAL_INFO=false")
	}
}

func TestLoad_PublicURLDefaultsToEmpty(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "some-secret")
	t.Setenv("SONORA_PUBLIC_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.PublicURL != "" {
		t.Errorf("PublicURL = %q, want empty", cfg.PublicURL)
	}
}

func TestLoad_PublicURLIsRead(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "some-secret")
	t.Setenv("SONORA_PUBLIC_URL", "https://music.example.com")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.PublicURL != "https://music.example.com" {
		t.Errorf("PublicURL = %q, want %q", cfg.PublicURL, "https://music.example.com")
	}
}

func TestParseLogLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"debug": slog.LevelDebug,
		"INFO":  slog.LevelInfo,
		"warn":  slog.LevelWarn,
		"error": slog.LevelError,
	}

	for value, want := range cases {
		got, err := ParseLogLevel(value)
		if err != nil {
			t.Errorf("ParseLogLevel(%q): unexpected error: %v", value, err)
			continue
		}
		if got != want {
			t.Errorf("ParseLogLevel(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestParseLogLevel_InvalidFallsBackToInfo(t *testing.T) {
	for _, value := range []string{"", "verbose"} {
		got, err := ParseLogLevel(value)
		if err == nil {
			t.Errorf("ParseLogLevel(%q): expected an error, got nil", value)
		}
		if got != slog.LevelInfo {
			t.Errorf("ParseLogLevel(%q) = %v, want %v", value, got, slog.LevelInfo)
		}
	}
}

func TestLoad_ExternalSourceIsOffByDefault(t *testing.T) {
	t.Setenv("SONORA_DATABASE_URL", "postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable")
	t.Setenv("SONORA_SECRET_KEY", "some-secret")
	t.Setenv("SONORA_SOURCE_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.SourceURL != "" {
		t.Errorf("SourceURL = %q, want empty", cfg.SourceURL)
	}
}
