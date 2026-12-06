package subsonic

import (
	"net/http"

	"github.com/raloonsoc/sonora/internal/rest"
)

// Endpoints Sonora deliberately does not implement. Advertising them with a
// clear protocol error lets clients hide the corresponding features instead
// of treating the server as broken.
var (
	unsupportedPodcastHandler = unsupported(
		"Sonora only manages the existing library and never downloads content",
	)
	unsupportedJukeboxHandler = unsupported("no server-side audio output")
	unsupportedVideoHandler   = unsupported("no video library")
)

func unsupported(reason string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, rest.CodeGeneric, "not supported by Sonora: "+reason)
	}
}
