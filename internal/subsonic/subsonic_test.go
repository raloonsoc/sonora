package subsonic

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

// testQueries connects to the real Postgres used by CI/local dev (see
// SONORA_TEST_DATABASE_URL) and truncates the tables this package's tests
// touch. subsonic handlers are read/write over real SQL (starring,
// browsing), so a mock would only prove the handler calls some interface —
// it would not catch a query returning the wrong rows, which is the class
// of bug this package actually had.
func testQueries(t *testing.T) *sqlc.Queries {
	t.Helper()

	dbURL := os.Getenv("SONORA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("SONORA_TEST_DATABASE_URL not set, skipping test that needs postgres")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(ctx, "TRUNCATE play_events, tracks, albums, artists, users, starred_items, ratings CASCADE"); err != nil {
		t.Fatalf("truncating tables: %v", err)
	}

	return sqlc.New(pool)
}

// handlerRequest builds a request for a direct handler test and attaches the
// user the auth middleware would normally have resolved into the context.
// Handlers no longer re-read the u query parameter themselves.
func handlerRequest(t *testing.T, queries *sqlc.Queries, method, target string) *http.Request {
	t.Helper()

	req := httptest.NewRequest(method, target, nil)
	username := req.URL.Query().Get("u")
	if username == "" {
		return req
	}

	user, err := queries.GetUserByUsername(t.Context(), username)
	if err != nil {
		t.Fatalf("loading test user %q: %v", username, err)
	}
	return withContextUser(req, user)
}

func withContextUser(r *http.Request, user sqlc.User) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), userContextKey{}, user))
}

type testErrorEnvelope struct {
	XMLName xml.Name `json:"-" xml:"subsonic-response"`
	Status  string   `json:"status" xml:"status,attr"`
	Error   struct {
		Code    int    `json:"code" xml:"code,attr"`
		Message string `json:"message" xml:"message,attr"`
	} `json:"error" xml:"error"`
}

// assertErrorResponse checks the Subsonic error envelope contract: HTTP 200
// even for failures, status="failed" and the expected numeric error code.
// It parses JSON or XML based on the response Content-Type.
func assertErrorResponse(t *testing.T, rec *httptest.ResponseRecorder, wantCode int) {
	t.Helper()

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (Subsonic errors use HTTP 200); body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var envelope testErrorEnvelope
	if strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		var wrapper struct {
			SubsonicResponse testErrorEnvelope `json:"subsonic-response"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &wrapper); err != nil {
			t.Fatalf("decoding JSON error envelope: %v\nbody: %s", err, rec.Body.String())
		}
		envelope = wrapper.SubsonicResponse
	} else {
		if err := xml.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decoding XML error envelope: %v\nbody: %s", err, rec.Body.String())
		}
	}

	if envelope.Status != "failed" {
		t.Errorf("status attribute = %q, want %q", envelope.Status, "failed")
	}
	if envelope.Error.Code != wantCode {
		t.Errorf("error code = %d, want %d (message: %q)", envelope.Error.Code, wantCode, envelope.Error.Message)
	}
	if envelope.Error.Message == "" {
		t.Error("error message is empty")
	}
}
