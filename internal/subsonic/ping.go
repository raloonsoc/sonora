package subsonic

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/deezer"
	"github.com/raloonsoc/sonora/internal/ingest"
	"github.com/raloonsoc/sonora/internal/source"
)

type Handler struct {
	DB                   *pgxpool.Pool
	Queries              *sqlc.Queries
	LyricsLRCLIBFallback bool
	SecretKey            string
	ExternalInfo         bool
	Deezer               *deezer.Client
	ScanStatus           *ingest.ScanStatus
	ScanTrigger          chan<- struct{}
	PublicURL            string
	Importer             *source.Importer // nil without an external source
	nowPlaying           nowPlayingTracker
}

func (h *Handler) PingHandler(w http.ResponseWriter, r *http.Request) {
	encodeResponse(w, r, newBaseResponse())
}
