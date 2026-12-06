package subsonic

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/raloonsoc/sonora/internal/auth"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

// getOpenSubsonicExtensions is the only endpoint the spec requires clients
// to reach before they have credentials, so it is exempt from Subsonic auth.
var unauthenticatedSubsonicPaths = map[string]struct{}{
	"/rest/getOpenSubsonicExtensions":      {},
	"/rest/getOpenSubsonicExtensions.view": {},
}

type userContextKey struct{}

// userFromContext returns the user authenticated by SubsonicAuthMiddleware.
func userFromContext(r *http.Request) (sqlc.User, bool) {
	user, ok := r.Context().Value(userContextKey{}).(sqlc.User)
	return user, ok
}

// currentUser fetches the authenticated user or writes the standard
// "not authorized" envelope. It lets handlers that need the user stay short.
func currentUser(w http.ResponseWriter, r *http.Request) (sqlc.User, bool) {
	user, ok := userFromContext(r)
	if !ok {
		writeError(w, r, rest.CodeNotAuthorized, "not authorized")
	}
	return user, ok
}

func SubsonicAuthMiddleware(queries *sqlc.Queries, jwtSecret string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodPost {
			if _, public := unauthenticatedSubsonicPaths[r.URL.Path]; public {
				next.ServeHTTP(w, r)
				return
			}
		}

		username := param(r, "u")
		password := param(r, "p")
		token := param(r, "t")
		salt := param(r, "s")

		if username == "" {
			writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: u")
			return
		}
		if password == "" && (token == "" || salt == "") {
			writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: p or t and s")
			return
		}

		user, err := queries.GetUserByUsername(r.Context(), username)
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, r, rest.CodeWrongCredentials, "wrong username or password")
			return
		}
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		plainPassword, err := auth.DecryptReversible(jwtSecret, user.PasswordSubsonicEncrypted)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}

		authenticated := false
		if password != "" {
			authenticated = passwordMatches(password, plainPassword)
		} else {
			authenticated = auth.VerifySubsonicToken(plainPassword, salt, token)
		}
		if !authenticated {
			writeError(w, r, rest.CodeWrongCredentials, "wrong username or password")
			return
		}

		ctx := context.WithValue(r.Context(), userContextKey{}, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// passwordMatches accepts both forms of legacy password auth defined by the
// Subsonic API: p=<plaintext> and p=enc:<hex-encoded plaintext>.
func passwordMatches(password, plainPassword string) bool {
	if encoded, ok := strings.CutPrefix(password, "enc:"); ok {
		decoded, err := hex.DecodeString(encoded)
		if err != nil {
			return false
		}
		password = string(decoded)
	}
	return subtle.ConstantTimeCompare([]byte(password), []byte(plainPassword)) == 1
}

func CORSMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "*")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}
