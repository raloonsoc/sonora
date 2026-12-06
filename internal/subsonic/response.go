package subsonic

import (
	"net/http"

	"github.com/raloonsoc/sonora/internal/rest"
)

// baseResponse keeps the local name used by every response type while the
// actual identity fields live in the shared wire-protocol package.
type baseResponse = rest.Response

func newBaseResponse() baseResponse {
	return rest.NewResponse()
}

// encodeResponse writes resp using the format requested by the client.
func encodeResponse(w http.ResponseWriter, r *http.Request, resp any) {
	rest.Encode(w, r, resp)
}

// writeError writes a Subsonic failure envelope (HTTP 200, status="failed").
func writeError(w http.ResponseWriter, r *http.Request, code int, message string) {
	rest.WriteError(w, r, code, message)
}

// param and params wrap the shared parameter readers so handlers can accept
// both GET query strings and formPost bodies without importing rest.
func param(r *http.Request, key string) string {
	return rest.Param(r, key)
}

func params(r *http.Request, key string) []string {
	return rest.Params(r, key)
}
