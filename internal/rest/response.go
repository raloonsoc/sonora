// Package rest implements the Subsonic REST wire-protocol pieces shared by
// the subsonic endpoint handlers and the streaming handler: request parameter
// access (query string or formPost body), the JSON/XML response envelope and
// the Subsonic error envelope.
package rest

import (
	"encoding/json"
	"encoding/xml"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
)

// Identity attributes every response advertises. Keep them in one place so
// successful responses and error envelopes can never disagree.
const (
	Version       = "1.16.1"
	ServerVersion = "0.3.0"
	ServerType    = "sonora"
	xmlns         = "http://subsonic.org/restapi"
)

const (
	CodeGeneric                  = 0
	CodeMissingParameter         = 10
	CodeVersionUnsupported       = 20
	CodeClientVersionUnsupported = 30
	CodeWrongCredentials         = 40
	CodeTokenAuthNotSupported    = 41
	CodeNotAuthorized            = 50
	CodeTrialExpired             = 60
	CodeDataNotFound             = 70
)

// Response is the identity block every Subsonic response starts with. The
// subsonic package aliases it as baseResponse and embeds it in each of its
// response structs; WriteError uses it for the failure envelope.
type Response struct {
	XMLName xml.Name `json:"-" xml:"subsonic-response"`
	Xmlns   string   `json:"-" xml:"xmlns,attr"`
	Status  string   `json:"status" xml:"status,attr"`
	Version string   `json:"version" xml:"version,attr"`
	Type    string   `json:"type" xml:"type,attr"`
	// ServerVersion identifies Sonora's own release (OpenSubsonic field).
	// ServerAPIVersion is the same API version as Version, under the legacy
	// Subsonic attribute name some clients (e.g. Amperfy) still read to
	// negotiate the API version before streaming.
	ServerVersion    string `json:"serverVersion" xml:"serverVersion,attr"`
	ServerAPIVersion string `json:"serverApiVersion" xml:"serverApiVersion,attr"`
	OpenSubsonic     bool   `json:"openSubsonic" xml:"openSubsonic,attr"`
}

// NewResponse returns the identity block for a successful response.
func NewResponse() Response {
	return Response{
		Xmlns:            xmlns,
		Status:           "ok",
		Version:          Version,
		Type:             ServerType,
		ServerVersion:    ServerVersion,
		ServerAPIVersion: Version,
		OpenSubsonic:     true,
	}
}

type errorEntry struct {
	Code    int    `json:"code" xml:"code,attr"`
	Message string `json:"message" xml:"message,attr"`
}

type errorResponse struct {
	Response
	Error errorEntry `json:"error" xml:"error"`
}

// WriteError writes a Subsonic failure envelope with HTTP 200, the transport
// Subsonic clients expect for protocol errors.
func WriteError(w http.ResponseWriter, r *http.Request, code int, message string) {
	base := NewResponse()
	base.Status = "failed"
	Encode(w, r, errorResponse{
		Response: base,
		Error:    errorEntry{Code: code, Message: message},
	})
}

// Param returns the first value for key from the query string or, for POST
// requests, an application/x-www-form-urlencoded body.
func Param(r *http.Request, key string) string {
	if err := r.ParseForm(); err != nil {
		return ""
	}
	return r.Form.Get(key)
}

// Params returns every value for key, preserving repeats such as
// id=..&id=... or songIdToAdd=..&songIdToAdd=...
func Params(r *http.Request, key string) []string {
	if err := r.ParseForm(); err != nil {
		return nil
	}
	return r.Form[key]
}

var jsonpCallbackPattern = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$.]*$`)

// Encode writes resp using the format requested by f: JSON for f=json, JSONP
// with a sanitized callback for f=jsonp, XML otherwise — XML is the original
// Subsonic default when f is omitted, and clients like Amperfy rely on it.
func Encode(w http.ResponseWriter, r *http.Request, resp any) {
	wrapped := map[string]any{"subsonic-response": resp}

	switch strings.ToLower(strings.TrimSpace(Param(r, "f"))) {
	case "json":
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(wrapped); err != nil {
			slog.Error("subsonic: encoding JSON response failed", "error", err)
		}
	case "jsonp":
		callback := Param(r, "callback")
		if !jsonpCallbackPattern.MatchString(callback) {
			callback = "callback"
		}
		body, err := json.Marshal(wrapped)
		if err != nil {
			slog.Error("subsonic: encoding JSONP response failed", "error", err)
			return
		}
		w.Header().Set("Content-Type", "application/javascript")
		if _, err := w.Write(append(append([]byte(callback+"("), body...), []byte(");")...)); err != nil {
			slog.Error("subsonic: writing JSONP response failed", "error", err)
		}
	default:
		w.Header().Set("Content-Type", "application/xml")
		if _, err := w.Write([]byte(xml.Header)); err != nil {
			slog.Error("subsonic: writing XML header failed", "error", err)
			return
		}
		if err := xml.NewEncoder(w).Encode(resp); err != nil {
			slog.Error("subsonic: encoding XML response failed", "error", err)
		}
	}
}
