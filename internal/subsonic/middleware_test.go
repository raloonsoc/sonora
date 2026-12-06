package subsonic

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raloonsoc/sonora/internal/auth"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
	"github.com/raloonsoc/sonora/internal/streaming"
)

const testJWTSecret = "test-secret-not-for-prod"

// seedUser creates a user the way sonora create-user does: a bcrypt hash for
// the future native API, and a separately AES-256-GCM-encrypted copy of the
// same plaintext password used only to answer the Subsonic MD5(password+salt)
// handshake, which requires the server to recover the plaintext.
func seedUser(t *testing.T, queries *sqlc.Queries, username, password string) sqlc.User {
	t.Helper()

	hashed, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("hashing password: %v", err)
	}
	encrypted, err := auth.EncryptReversible(testJWTSecret, password)
	if err != nil {
		t.Fatalf("encrypting password: %v", err)
	}

	user, err := queries.CreateUser(context.Background(), sqlc.CreateUserParams{
		Username:                  username,
		PasswordEncrypted:         hashed,
		PasswordSubsonicEncrypted: encrypted,
	})
	if err != nil {
		t.Fatalf("creating user: %v", err)
	}
	return user
}

func subsonicToken(password, salt string) string {
	return fmt.Sprintf("%x", md5.Sum([]byte(password+salt)))
}

func TestSubsonicAuthMiddleware_ValidCredentials(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "correct-horse")

	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	mw := SubsonicAuthMiddleware(queries, testJWTSecret, next)

	salt := "s4lt"
	req := httptest.NewRequest(http.MethodGet, "/rest/ping?u=alice&s="+salt+"&t="+subsonicToken("correct-horse", salt), nil)
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !called {
		t.Error("next handler was not called for valid credentials")
	}
}

func TestSubsonicAuthMiddleware_AllowsOpenSubsonicExtensionsWithoutCredentials(t *testing.T) {
	queries := testQueries(t)
	mux := SubsonicAuthMiddleware(queries, testJWTSecret, NewRouter(
		&Handler{Queries: queries},
		&streaming.Handler{Queries: queries},
	))

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		for _, path := range []string{
			"/rest/getOpenSubsonicExtensions",
			"/rest/getOpenSubsonicExtensions.view",
		} {
			t.Run(method+" "+path, func(t *testing.T) {
				req := httptest.NewRequest(method, path+"?f=json", nil)
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)

				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), `"openSubsonicExtensions"`) {
					t.Errorf("body = %s, want the extensions response", rec.Body.String())
				}
			})
		}
	}
}

func TestSubsonicAuthMiddleware_StillRequiresCredentialsForOtherEndpoints(t *testing.T) {
	queries := testQueries(t)
	mux := SubsonicAuthMiddleware(queries, testJWTSecret, NewRouter(
		&Handler{Queries: queries},
		&streaming.Handler{Queries: queries},
	))

	req := httptest.NewRequest(http.MethodGet, "/rest/ping?f=json", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestSubsonicAuthMiddleware_PlaintextPassword(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "correct-horse")

	for name, req := range map[string]*http.Request{
		"GET query": httptest.NewRequest(http.MethodGet, "/rest/ping?u=alice&p=correct-horse", nil),
		"POST form": func() *http.Request {
			req := httptest.NewRequest(http.MethodPost, "/rest/ping", strings.NewReader("u=alice&p=correct-horse"))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return req
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			called := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				if user, ok := userFromContext(r); !ok || user.Username != "alice" {
					t.Errorf("authenticated user = %+v, %v; want alice", user, ok)
				}
			})
			mw := SubsonicAuthMiddleware(queries, testJWTSecret, next)

			rec := httptest.NewRecorder()
			mw.ServeHTTP(rec, req)

			if !called {
				t.Error("next handler was not called for a valid plaintext password")
			}
		})
	}
}

func TestSubsonicAuthMiddleware_EncodedPassword(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "correct-horse")

	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })
	mw := SubsonicAuthMiddleware(queries, testJWTSecret, next)

	encoded := hex.EncodeToString([]byte("correct-horse"))
	req := httptest.NewRequest(http.MethodGet, "/rest/ping?u=alice&p=enc:"+encoded, nil)
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	if !called {
		t.Error("next handler was not called for a valid enc: password")
	}
}

func TestSubsonicAuthMiddleware_WrongPlaintextPassword(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "correct-horse")

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("next handler was called despite a wrong password")
	})
	mw := SubsonicAuthMiddleware(queries, testJWTSecret, next)

	for name, password := range map[string]string{
		"wrong password":  "wrong-horse",
		"malformed hex":   "enc:not-hex",
		"empty enc value": "enc:",
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/rest/ping?u=alice&p="+password, nil)
			rec := httptest.NewRecorder()
			mw.ServeHTTP(rec, req)

			assertErrorResponse(t, rec, rest.CodeWrongCredentials)
		})
	}
}

func TestSubsonicAuthMiddleware_WrongPassword(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "correct-horse")

	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	})
	mw := SubsonicAuthMiddleware(queries, testJWTSecret, next)

	salt := "s4lt"
	// Token computed from the wrong password: should fail even though the
	// username exists and the request is otherwise well-formed.
	req := httptest.NewRequest(http.MethodGet, "/rest/ping?u=alice&s="+salt+"&t="+subsonicToken("wrong-password", salt)+"&f=json", nil)
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	assertErrorResponse(t, rec, rest.CodeWrongCredentials)
	if called {
		t.Error("next handler was called despite wrong password")
	}
}

func TestSubsonicAuthMiddleware_UnknownUser(t *testing.T) {
	queries := testQueries(t)

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("next handler should not be called for an unknown user")
	})
	mw := SubsonicAuthMiddleware(queries, testJWTSecret, next)

	salt := "s4lt"
	req := httptest.NewRequest(http.MethodGet, "/rest/ping?u=ghost&s="+salt+"&t="+subsonicToken("anything", salt), nil)
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	assertErrorResponse(t, rec, rest.CodeWrongCredentials)
}

func TestSubsonicAuthMiddleware_MissingParams(t *testing.T) {
	queries := testQueries(t)

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("next handler should not be called when auth params are missing")
	})
	mw := SubsonicAuthMiddleware(queries, testJWTSecret, next)

	for name, query := range map[string]string{
		"missing username": "s=salt&t=abc",
		"missing token":    "u=alice&s=salt",
		"missing salt":     "u=alice&t=abc",
		"all missing":      "",
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/rest/ping?"+query, nil)
			rec := httptest.NewRecorder()
			mw.ServeHTTP(rec, req)

			assertErrorResponse(t, rec, rest.CodeMissingParameter)
		})
	}
}

// A stale/wrong JWTSecret means DecryptReversible fails (GCM authentication
// fails on ciphertext encrypted under a different key), which must surface
// as 500, not as a silent auth bypass or a panic.
func TestSubsonicAuthMiddleware_WrongServerSecretFailsClosed(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "correct-horse")

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("next handler should not be called when the server can't decrypt the stored password")
	})
	mw := SubsonicAuthMiddleware(queries, "a-different-secret-entirely", next)

	salt := "s4lt"
	req := httptest.NewRequest(http.MethodGet, "/rest/ping?u=alice&s="+salt+"&t="+subsonicToken("correct-horse", salt), nil)
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	assertErrorResponse(t, rec, rest.CodeGeneric)
}

func TestCORSMiddleware_PreflightRequest(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("next handler should not be called for an OPTIONS preflight")
	})
	mw := CORSMiddleware(next)

	req := httptest.NewRequest(http.MethodOptions, "/rest/ping", nil)
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "*")
	}
}

func TestCORSMiddleware_PassesThroughNonOptions(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	mw := CORSMiddleware(next)

	req := httptest.NewRequest(http.MethodGet, "/rest/ping", nil)
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	if !called {
		t.Error("next handler was not called for a GET request")
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "*")
	}
}
