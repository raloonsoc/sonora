package subsonic

import (
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/auth"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type usersSubsonicResponse struct {
	baseResponse
	Users usersElement `json:"users" xml:"users"`
}

type usersElement struct {
	User []userEntry `json:"user,omitempty" xml:"user"`
}

// newUserEntry maps Sonora's single is_admin flag onto the Subsonic role set.
// Subsonic clients read the individual roles, so the ones Sonora effectively
// grants to every user are reported as true.
func (h *Handler) newUserEntry(user sqlc.User) userEntry {
	return userEntry{
		Username:          user.Username,
		AdminRole:         user.IsAdmin,
		SettingsRole:      false,
		StreamRole:        true,
		DownloadRole:      true,
		PlaylistRole:      true,
		CoverArtRole:      true,
		UploadRole:        h.canImport(user),
		CommentRole:       true,
		ShareRole:         true,
		ScrobblingEnabled: true,
	}
}

func requireAdmin(w http.ResponseWriter, r *http.Request) (sqlc.User, bool) {
	user, ok := currentUser(w, r)
	if !ok {
		return user, false
	}
	if !user.IsAdmin {
		writeError(w, r, rest.CodeNotAuthorized, "user is not authorized")
		return user, false
	}
	return user, true
}

func (h *Handler) GetUsersHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}

	users, err := h.Queries.ListUsers(r.Context())
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	entries := make([]userEntry, 0, len(users))
	for _, user := range users {
		entries = append(entries, h.newUserEntry(user))
	}

	encodeResponse(w, r, usersSubsonicResponse{
		baseResponse: newBaseResponse(),
		Users:        usersElement{User: entries},
	})
}

func (h *Handler) CreateUserHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}

	username := strings.TrimSpace(param(r, "username"))
	password := param(r, "password")
	if username == "" || password == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameters are missing: username and password")
		return
	}
	plain, err := decodePasswordParam(password)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "invalid password encoding")
		return
	}
	hashed, encrypted, err := auth.NewUserCredentials(h.SecretKey, plain)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	if _, err := h.Queries.CreateUser(r.Context(), sqlc.CreateUserParams{
		Username:                  username,
		PasswordEncrypted:         hashed,
		PasswordSubsonicEncrypted: encrypted,
		IsAdmin:                   paramBool(r, "adminRole"),
		UploadRole:                paramBool(r, "uploadRole"),
	}); err != nil {
		if isUniqueViolation(err) {
			writeError(w, r, rest.CodeGeneric, "user already exists")
			return
		}
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) UpdateUserHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}

	username := strings.TrimSpace(param(r, "username"))
	if username == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: username")
		return
	}
	user, err := h.Queries.GetUserByUsername(r.Context(), username)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, rest.CodeDataNotFound, "user not found")
		return
	}
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	if raw := param(r, "adminRole"); raw != "" {
		isAdmin, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid adminRole")
			return
		}
		if err := h.Queries.UpdateUserAdmin(r.Context(), sqlc.UpdateUserAdminParams{
			ID:      user.ID,
			IsAdmin: isAdmin,
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
	}

	if raw := param(r, "uploadRole"); raw != "" {
		uploadRole, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid uploadRole")
			return
		}
		if err := h.Queries.UpdateUserUploadRole(r.Context(), sqlc.UpdateUserUploadRoleParams{
			ID:         user.ID,
			UploadRole: uploadRole,
		}); err != nil {
			writeError(w, r, rest.CodeGeneric, "internal error")
			return
		}
	}

	if password := param(r, "password"); password != "" {
		if !h.updatePassword(w, r, user.ID, password) {
			return
		}
	}

	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) DeleteUserHandler(w http.ResponseWriter, r *http.Request) {
	current, ok := requireAdmin(w, r)
	if !ok {
		return
	}

	username := strings.TrimSpace(param(r, "username"))
	if username == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: username")
		return
	}
	user, err := h.Queries.GetUserByUsername(r.Context(), username)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, rest.CodeDataNotFound, "user not found")
		return
	}
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	if user.ID == current.ID {
		writeError(w, r, rest.CodeGeneric, "cannot delete your own user")
		return
	}

	if err := h.Queries.DeleteUser(r.Context(), user.ID); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) ChangePasswordHandler(w http.ResponseWriter, r *http.Request) {
	current, ok := currentUser(w, r)
	if !ok {
		return
	}

	username := strings.TrimSpace(param(r, "username"))
	password := param(r, "password")
	if username == "" || password == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameters are missing: username and password")
		return
	}
	user, err := h.Queries.GetUserByUsername(r.Context(), username)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, rest.CodeDataNotFound, "user not found")
		return
	}
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	if user.ID != current.ID && !current.IsAdmin {
		writeError(w, r, rest.CodeNotAuthorized, "user is not authorized")
		return
	}

	if !h.updatePassword(w, r, user.ID, password) {
		return
	}
	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) GetAvatarHandler(w http.ResponseWriter, r *http.Request) {
	if param(r, "username") == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: username")
		return
	}
	writeError(w, r, rest.CodeDataNotFound, "avatar not found")
}

// updatePassword re-encodes a plaintext or enc:<hex> password.
func (h *Handler) updatePassword(w http.ResponseWriter, r *http.Request, userID pgtype.UUID, password string) bool {
	plain, err := decodePasswordParam(password)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "invalid password encoding")
		return false
	}
	hashed, encrypted, err := auth.NewUserCredentials(h.SecretKey, plain)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return false
	}
	if err := h.Queries.UpdateUserPassword(r.Context(), sqlc.UpdateUserPasswordParams{
		ID:                        userID,
		PasswordEncrypted:         hashed,
		PasswordSubsonicEncrypted: encrypted,
	}); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return false
	}
	return true
}

func decodePasswordParam(value string) (string, error) {
	encoded, ok := strings.CutPrefix(value, "enc:")
	if !ok {
		return value, nil
	}
	decoded, err := hex.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}

func paramBool(r *http.Request, key string) bool {
	value, err := strconv.ParseBool(param(r, key))
	return err == nil && value
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
