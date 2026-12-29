package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // the alpine runtime image ships no zoneinfo

	"github.com/raloonsoc/sonora/internal/auth"
	"github.com/raloonsoc/sonora/internal/config"
	"github.com/raloonsoc/sonora/internal/db"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/deezer"
	"github.com/raloonsoc/sonora/internal/ingest"
	"github.com/raloonsoc/sonora/internal/share"
	"github.com/raloonsoc/sonora/internal/source"
	"github.com/raloonsoc/sonora/internal/streaming"
	"github.com/raloonsoc/sonora/internal/subsonic"
)

func main() {

	if len(os.Args) > 1 && os.Args[1] == "create-user" {
		createUserCmd(os.Args[2:])
		return
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	applyLogLevel(cfg.LogLevel)

	shutdownCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.RunMigration(cfg.DatabaseURL); err != nil {
		slog.Error("failed to run migrations", "error", err)
		os.Exit(1)
	}

	queries := sqlc.New(pool)
	var deezerClient *deezer.Client
	if cfg.ArtistImages || cfg.ExternalInfo {
		deezerClient = deezer.NewClient(&http.Client{Timeout: 10 * time.Second})
	}
	var artistImageFetcher ingest.ArtistImageFetcher
	if cfg.ArtistImages {
		artistImageFetcher = ingest.NewDeezerArtistImageFetcher(deezerClient)
	}
	handler := &streaming.Handler{Queries: queries, TranscodeCacheDir: filepath.Join(cfg.TranscodeCachePath, "transcodes"), TranscodeSem: make(chan struct{}, cfg.TranscodeWorkers)}

	shareHandler := &share.Handler{Queries: queries, Streams: handler}

	scanStatus := ingest.NewScanStatus()
	scanTrigger := make(chan struct{}, 1)
	subsonicHandler := &subsonic.Handler{
		DB:                   pool,
		Queries:              queries,
		LyricsLRCLIBFallback: cfg.LyricsLRCLIBFallback,
		SecretKey:            cfg.SecretKey,
		ExternalInfo:         cfg.ExternalInfo,
		Deezer:               deezerClient,
		ScanStatus:           scanStatus,
		ScanTrigger:          scanTrigger,
		PublicURL:            cfg.PublicURL,
	}
	ingestQueue := ingest.NewQueue()

	var importer *source.Importer
	if cfg.SourceURL != "" {
		client, err := source.NewClient(cfg.SourceURL, cfg.SourceToken)
		if err != nil {
			slog.Error("invalid SONORA_SOURCE_URL", "error", err)
			os.Exit(1)
		}
		importer, err = source.NewImporter(client, queries, cfg.LibraryPath, ingestQueue.Ingest)
		if err != nil {
			slog.Error("failed to set up the external source", "error", err)
			os.Exit(1)
		}
		subsonicHandler.Importer = importer
		go importer.Run(shutdownCtx)
	}
	mux := subsonic.NewRouter(subsonicHandler, handler)

	go ingestQueue.Run(context.Background(), func(path string) error {
		err := ingest.ProcessFile(context.Background(), path, queries, cfg.CoverArtDir)
		var videoErr *ingest.VideoFileError
		if errors.As(err, &videoErr) {
			scanStatus.MarkVideoSkipped(videoErr.Path, videoErr.ModTime, videoErr.Size)
			slog.Info("ingest: skipping video file", "path", path)
		} else if err != nil {
			slog.Error("ingest: processing file failed", "path", path, "error", err)
		}
		return err
	})

	interval := time.Duration(cfg.IngestPollIntervalSeconds) * time.Second
	go func() {
		if err := ingest.WatchLibrary(context.Background(), cfg.LibraryPath, interval, queries, ingestQueue.Scanned(), scanTrigger, scanStatus); err != nil {
			slog.Error("ingest: watcher failed", "error", err)
		}
	}()

	if artistImageFetcher != nil {
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				if err := ingest.BackfillArtistImages(shutdownCtx, queries, artistImageFetcher, ingest.ArtistImageBackfillBatchSize, ingest.ArtistImageBackfillDelay); err != nil {
					slog.Error("ingest: artist image backfill failed", "error", err)
				}
				select {
				case <-shutdownCtx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}

	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			if err := streaming.CleanupExpiredCache(handler.TranscodeCacheDir, 30*24*time.Hour); err != nil {
				slog.Error("streaming: cache cleanup failed", "error", err)
			}
			if importer != nil {
				if err := importer.Cleanup(context.Background(), 30*24*time.Hour); err != nil {
					slog.Error("source: cleaning up old search results failed", "error", err)
				}
			}
		}
	}()

	slog.Info("starting sonora", "http_addr", cfg.HTTPAddr)
	protectedMux := subsonic.SubsonicAuthMiddleware(queries, cfg.SecretKey, mux)
	corsProtectedMux := subsonic.CORSMiddleware(protectedMux)

	rootMux := http.NewServeMux()
	rootMux.Handle("/rest/", corsProtectedMux)
	rootMux.HandleFunc("GET /img/{id}", subsonicHandler.ImageHandler)
	shareHandler.Register(rootMux)

	loggedMux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slog.Info("request", "method", r.Method, "path", r.URL.Path, "remote", r.RemoteAddr)
		rootMux.ServeHTTP(w, r)
	})
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           loggedMux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	serverErr := make(chan error, 1)

	go func() {
		err := srv.ListenAndServe()
		serverErr <- err
	}()

	select {
	case <-shutdownCtx.Done():
		slog.Info("shutting down")
		ctxShutdown, cancel := context.WithTimeout(shutdownCtx, 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctxShutdown); err != nil {
			slog.Error("graceful shutdown failed", "error", err)
		}
	case err := <-serverErr:
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

func applyLogLevel(value string) {
	level, err := config.ParseLogLevel(value)
	if err != nil {
		slog.Warn("invalid SONORA_LOG_LEVEL, defaulting to info", "value", value)
	}
	slog.SetLogLoggerLevel(level)
}

func createUserCmd(args []string) {
	fs := flag.NewFlagSet("create-user", flag.ExitOnError)
	username := fs.String("username", "", "username")
	password := fs.String("password", "", "password")
	admin := fs.Bool("admin", false, "make this user admin")
	_ = fs.Parse(args) // ExitOnError already terminates the process on failure

	if *username == "" || *password == "" {
		slog.Error("create-user: --username and --password are required")
		os.Exit(1)
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}
	applyLogLevel(cfg.LogLevel)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	queries := sqlc.New(pool)

	hashed, encrypted, err := auth.NewUserCredentials(cfg.SecretKey, *password)
	if err != nil {
		slog.Error("failed to hash password", "error", err)
		os.Exit(1)
	}

	user, err := queries.CreateUser(ctx, sqlc.CreateUserParams{
		Username:                  *username,
		PasswordEncrypted:         hashed,
		PasswordSubsonicEncrypted: encrypted,
		IsAdmin:                   *admin,
	})
	if err != nil {
		slog.Error("failed to create user", "error", err)
		os.Exit(1)
	}
	slog.Info("user created", "username", user.Username, "id", user.ID.String())
}
