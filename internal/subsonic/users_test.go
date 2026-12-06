package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/auth"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

func seedAdmin(t *testing.T, queries *sqlc.Queries, username, password string) sqlc.User {
	t.Helper()
	user := seedUser(t, queries, username, password)
	if err := queries.UpdateUserAdmin(t.Context(), sqlc.UpdateUserAdminParams{
		ID:      user.ID,
		IsAdmin: true,
	}); err != nil {
		t.Fatalf("making %s an admin: %v", username, err)
	}
	user.IsAdmin = true
	return user
}

type usersPayload struct {
	SubsonicResponse struct {
		Status string `json:"status"`
		Users  struct {
			User []struct {
				Username     string `json:"username"`
				AdminRole    bool   `json:"adminRole"`
				DownloadRole bool   `json:"downloadRole"`
				SettingsRole bool   `json:"settingsRole"`
				ShareRole    bool   `json:"shareRole"`
			} `json:"user"`
		} `json:"users"`
	} `json:"subsonic-response"`
}

func TestGetUsersHandler_AdminListsUsers(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getUsers?u=admin&f=json")
	rec := httptest.NewRecorder()
	h.GetUsersHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload usersPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}

	users := payload.SubsonicResponse.Users.User
	if len(users) != 2 {
		t.Fatalf("users = %d, want 2", len(users))
	}
	byName := make(map[string]bool)
	roles := make(map[string]bool)
	for _, user := range users {
		byName[user.Username] = user.AdminRole
		roles[user.Username] = user.DownloadRole && user.ShareRole && !user.SettingsRole
	}
	if !byName["admin"] {
		t.Error("admin is not reported as adminRole")
	}
	if byName["alice"] {
		t.Error("alice is unexpectedly adminRole")
	}
	for _, name := range []string{"admin", "alice"} {
		if !roles[name] {
			t.Errorf("%s role mapping does not match the documented set", name)
		}
	}
}

func TestGetUsersHandler_NonAdminForbidden(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getUsers?u=alice")
	rec := httptest.NewRecorder()
	h.GetUsersHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestCreateUserHandler_AdminCreatesUser(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createUser?u=admin&username=bob&password=s3cret&adminRole=true&f=json")
	rec := httptest.NewRecorder()
	h.CreateUserHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	bob, err := queries.GetUserByUsername(t.Context(), "bob")
	if err != nil {
		t.Fatalf("loading created user: %v", err)
	}
	if !bob.IsAdmin {
		t.Error("bob is not admin but adminRole=true was sent")
	}
	if !auth.VerifyPassword(bob.PasswordEncrypted, "s3cret") {
		t.Error("stored bcrypt hash does not match the requested password")
	}
	plain, err := auth.DecryptReversible(testJWTSecret, bob.PasswordSubsonicEncrypted)
	if err != nil {
		t.Fatalf("decrypting subsonic password: %v", err)
	}
	if plain != "s3cret" {
		t.Errorf("subsonic password = %q, want %q", plain, "s3cret")
	}
}

func TestCreateUserHandler_EncodedPassword(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createUser?u=admin&username=bob&password=enc:706c61696e&f=json")
	rec := httptest.NewRecorder()
	h.CreateUserHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	bob, err := queries.GetUserByUsername(t.Context(), "bob")
	if err != nil {
		t.Fatalf("loading created user: %v", err)
	}
	if !auth.VerifyPassword(bob.PasswordEncrypted, "plain") {
		t.Error("enc:<hex> password was not decoded before hashing")
	}
}

func TestCreateUserHandler_DuplicateUsername(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createUser?u=admin&username=admin&password=pw")
	rec := httptest.NewRecorder()
	h.CreateUserHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeGeneric)
}

func TestCreateUserHandler_MissingPassword(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createUser?u=admin&username=bob")
	rec := httptest.NewRecorder()
	h.CreateUserHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestCreateUserHandler_NonAdminForbidden(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/createUser?u=alice&username=bob&password=pw")
	rec := httptest.NewRecorder()
	h.CreateUserHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestUpdateUserHandler_ChangesAdminAndPassword(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "old")
	seedAdmin(t, queries, "admin", "pw")
	if _, err := queries.CreateRefreshToken(t.Context(), sqlc.CreateRefreshTokenParams{
		UserID:    alice.ID,
		TokenHash: auth.HashRefreshToken("refresh"),
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true},
	}); err != nil {
		t.Fatalf("creating refresh token: %v", err)
	}
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/updateUser?u=admin&username=alice&adminRole=true&password=new&f=json")
	rec := httptest.NewRecorder()
	h.UpdateUserHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated, err := queries.GetUser(t.Context(), alice.ID)
	if err != nil {
		t.Fatalf("loading updated user: %v", err)
	}
	if !updated.IsAdmin {
		t.Error("adminRole=true was not applied")
	}
	if !auth.VerifyPassword(updated.PasswordEncrypted, "new") {
		t.Error("stored bcrypt hash does not match the new password")
	}
	if _, err := queries.GetRefreshTokenByHash(t.Context(), auth.HashRefreshToken("refresh")); err == nil {
		t.Error("refresh token still exists after password change")
	}
}

func TestUpdateUserHandler_NonAdminForbidden(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "bob", "pw")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/updateUser?u=alice&username=bob&adminRole=true")
	rec := httptest.NewRecorder()
	h.UpdateUserHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestUpdateUserHandler_UnknownUser(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/updateUser?u=admin&username=ghost&adminRole=true")
	rec := httptest.NewRecorder()
	h.UpdateUserHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestDeleteUserHandler_DeletesOtherUser(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	seedUser(t, queries, "bob", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/deleteUser?u=admin&username=bob&f=json")
	rec := httptest.NewRecorder()
	h.DeleteUserHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if _, err := queries.GetUserByUsername(t.Context(), "bob"); err == nil {
		t.Error("bob still exists after deleteUser")
	}
}

func TestDeleteUserHandler_CannotDeleteSelf(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/deleteUser?u=admin&username=admin")
	rec := httptest.NewRecorder()
	h.DeleteUserHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeGeneric)
	if _, err := queries.GetUserByUsername(t.Context(), "admin"); err != nil {
		t.Errorf("admin was deleted despite the self-delete guard: %v", err)
	}
}

func TestDeleteUserHandler_NonAdminForbidden(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "bob", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/deleteUser?u=alice&username=bob")
	rec := httptest.NewRecorder()
	h.DeleteUserHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestChangePasswordHandler_Self(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "old")
	if _, err := queries.CreateRefreshToken(t.Context(), sqlc.CreateRefreshTokenParams{
		UserID:    alice.ID,
		TokenHash: auth.HashRefreshToken("refresh"),
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true},
	}); err != nil {
		t.Fatalf("creating refresh token: %v", err)
	}
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/changePassword?u=alice&username=alice&password=new&f=json")
	rec := httptest.NewRecorder()
	h.ChangePasswordHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated, err := queries.GetUser(t.Context(), alice.ID)
	if err != nil {
		t.Fatalf("loading user: %v", err)
	}
	if !auth.VerifyPassword(updated.PasswordEncrypted, "new") {
		t.Error("password was not changed")
	}
	if _, err := queries.GetRefreshTokenByHash(t.Context(), auth.HashRefreshToken("refresh")); err == nil {
		t.Error("refresh token still exists after changePassword")
	}
}

func TestChangePasswordHandler_OtherNonAdminForbidden(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "bob", "pw")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/changePassword?u=alice&username=bob&password=new")
	rec := httptest.NewRecorder()
	h.ChangePasswordHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestChangePasswordHandler_AdminChangesOther(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	alice := seedUser(t, queries, "alice", "old")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/changePassword?u=admin&username=alice&password=new&f=json")
	rec := httptest.NewRecorder()
	h.ChangePasswordHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated, err := queries.GetUser(t.Context(), alice.ID)
	if err != nil {
		t.Fatalf("loading user: %v", err)
	}
	if !auth.VerifyPassword(updated.PasswordEncrypted, "new") {
		t.Error("admin could not change another user's password")
	}
}

func TestChangePasswordHandler_MissingPassword(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/changePassword?u=alice&username=alice")
	rec := httptest.NewRecorder()
	h.ChangePasswordHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestCreateUserHandler_FormPost(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	h := &Handler{Queries: queries, JWTSecret: testJWTSecret}

	form := url.Values{"username": {"bob"}, "password": {"pw"}, "f": {"json"}}
	req := httptest.NewRequest(http.MethodPost, "/rest/createUser", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	admin, err := queries.GetUserByUsername(t.Context(), "admin")
	if err != nil {
		t.Fatalf("loading admin: %v", err)
	}
	req = withContextUser(req, admin)
	rec := httptest.NewRecorder()
	h.CreateUserHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if _, err := queries.GetUserByUsername(t.Context(), "bob"); err != nil {
		t.Errorf("formPost createUser did not create the user: %v", err)
	}
}

func TestGetAvatarHandler_NotFound(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodGet, "/rest/getAvatar?username=alice&f=json", nil)
	rec := httptest.NewRecorder()
	h.GetAvatarHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestGetAvatarHandler_MissingUsername(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodGet, "/rest/getAvatar", nil)
	rec := httptest.NewRecorder()
	h.GetAvatarHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}
