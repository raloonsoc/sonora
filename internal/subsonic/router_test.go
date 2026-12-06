package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/raloonsoc/sonora/internal/rest"
	"github.com/raloonsoc/sonora/internal/streaming"
)

// Every Subsonic client sends endpoints with a legacy ".view" suffix
// (getArtists.view), and some also without it. NewRouter registers both
// forms for every route via its register() closure; this test locks in
// that both forms actually reach the handler, since a route added without
// going through register() would silently only work for one of the two.
func TestNewRouter_RegistersBothViewSuffixedAndBareRoutes(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	mux := NewRouter(&Handler{Queries: queries}, &streaming.Handler{Queries: queries})

	for _, path := range []string{"/rest/ping", "/rest/ping.view"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			req := httptest.NewRequest(method, path, nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("%s %s: status = %d, want %d", method, path, rec.Code, http.StatusOK)
			}
		}
	}
}

func TestNewRouter_ReadsUrlEncodedPostParameters(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")

	mux := NewRouter(&Handler{Queries: queries}, &streaming.Handler{Queries: queries})

	form := url.Values{"username": {"alice"}, "f": {"json"}}
	req := httptest.NewRequest(http.MethodPost, "/rest/getUser", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req = withContextUser(req, user)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			User struct {
				Username string `json:"username"`
			} `json:"user"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if payload.SubsonicResponse.User.Username != "alice" {
		t.Errorf("username = %q, want %q", payload.SubsonicResponse.User.Username, "alice")
	}
}

func TestNewRouter_UnsupportedEndpointsReturnErrorEnvelope(t *testing.T) {
	queries := testQueries(t)
	mux := NewRouter(&Handler{Queries: queries}, &streaming.Handler{Queries: queries})

	for _, endpoint := range []string{"getPodcasts", "jukeboxControl", "getVideos"} {
		t.Run(endpoint, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/rest/"+endpoint, nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			assertErrorResponse(t, rec, rest.CodeGeneric)
			if !strings.Contains(rec.Body.String(), "not supported by Sonora:") {
				t.Errorf("body = %s, want unsupported-endpoint explanation", rec.Body.String())
			}
		})
	}
}

func TestNewRouter_UnknownRouteIs404(t *testing.T) {
	queries := testQueries(t)
	mux := NewRouter(&Handler{Queries: queries}, &streaming.Handler{Queries: queries})

	req := httptest.NewRequest(http.MethodGet, "/rest/doesNotExist", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}
