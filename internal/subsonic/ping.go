package subsonic

import (
	"net/http"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/deezer"
	"github.com/raloonsoc/sonora/internal/ingest"
)

type Handler struct {
	Queries              *sqlc.Queries
	LyricsLRCLIBFallback bool
	JWTSecret            string
	ExternalInfo         bool
	Deezer               *deezer.Client
	ScanStatus           *ingest.ScanStatus
	ScanTrigger          chan<- struct{}
	PublicURL            string
	nowPlaying           nowPlayingTracker
}

func (h *Handler) PingHandler(w http.ResponseWriter, r *http.Request) {
	encodeResponse(w, r, newBaseResponse())
}
