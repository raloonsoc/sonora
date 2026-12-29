package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

func TestGetUserHandler_ReflectsAdminFlag(t *testing.T) {
	queries := testQueries(t)
	if _, err := queries.CreateUser(t.Context(), sqlc.CreateUserParams{
		Username: "admin", PasswordEncrypted: []byte("x"), PasswordSubsonicEncrypted: []byte("y"), IsAdmin: true,
	}); err != nil {
		t.Fatalf("seeding admin user: %v", err)
	}
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getUser?u=admin&username=admin&f=json")
	rec := httptest.NewRecorder()
	h.GetUserHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			User struct {
				Username            string `json:"username"`
				AdminRole           bool   `json:"adminRole"`
				VideoConversionRole *bool  `json:"videoConversionRole"`
			} `json:"user"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if !payload.SubsonicResponse.User.AdminRole {
		t.Error("adminRole = false, want true for an admin user")
	}
	if payload.SubsonicResponse.User.VideoConversionRole == nil {
		t.Error("videoConversionRole is missing from the user response")
	}

	body, err := xml.Marshal((&Handler{}).newUserEntry(sqlc.User{Username: "admin"}))
	if err != nil {
		t.Fatalf("marshaling user XML: %v", err)
	}
	if !strings.Contains(string(body), `videoConversionRole="false"`) {
		t.Errorf("user XML has no videoConversionRole attribute: %s", body)
	}
}

func TestGetUserHandler_NonAdmin(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getUser?u=alice&username=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetUserHandler(rec, req)

	var payload struct {
		SubsonicResponse struct {
			User struct {
				AdminRole bool `json:"adminRole"`
			} `json:"user"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if payload.SubsonicResponse.User.AdminRole {
		t.Error("adminRole = true, want false for a non-admin user")
	}
}

func TestGetUserHandler_UnknownUser(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getUser?u=alice&username=ghost")
	rec := httptest.NewRecorder()
	h.GetUserHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestGetUserHandler_OtherUserForbiddenForNonAdmin(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "bob", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getUser?u=alice&username=bob")
	rec := httptest.NewRecorder()
	h.GetUserHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestGetUserHandler_AdminReadsOtherUser(t *testing.T) {
	queries := testQueries(t)
	seedAdmin(t, queries, "admin", "pw")
	seedUser(t, queries, "bob", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getUser?u=admin&username=bob&f=json")
	rec := httptest.NewRecorder()
	h.GetUserHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestGetUserHandler_MissingUsername(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getUser?u=alice")
	rec := httptest.NewRecorder()
	h.GetUserHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestGetLicenseHandler_AlwaysValid(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodGet, "/rest/getLicense?f=json", nil)
	rec := httptest.NewRecorder()
	h.GetLicenseHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			License struct {
				Valid bool `json:"valid"`
			} `json:"license"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if !payload.SubsonicResponse.License.Valid {
		t.Error("license.valid = false, want true")
	}
}

func TestGetOpenSubsonicExtensionsHandler(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodGet, "/rest/getOpenSubsonicExtensions?f=json", nil)
	rec := httptest.NewRecorder()
	h.GetOpenSubsonicExtensionsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			OpenSubsonicExtensions []struct {
				Name     string `json:"name"`
				Versions []int  `json:"versions"`
			} `json:"openSubsonicExtensions"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}

	extensions := make(map[string][]int)
	for _, extension := range payload.SubsonicResponse.OpenSubsonicExtensions {
		extensions[extension.Name] = extension.Versions
	}
	for name, want := range map[string][]int{
		"songLyrics":      {1, 2},
		"formPost":        {1},
		"indexBasedQueue": {1},
	} {
		versions, ok := extensions[name]
		if !ok {
			t.Errorf("missing %q extension", name)
			continue
		}
		if !slices.Equal(versions, want) {
			t.Errorf("%s versions = %v, want %v", name, versions, want)
		}
	}
}

func TestGetMusicFoldersHandler(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodGet, "/rest/getMusicFolders?f=json", nil)
	rec := httptest.NewRecorder()
	h.GetMusicFoldersHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestPingHandler(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodGet, "/rest/ping?f=json", nil)
	rec := httptest.NewRecorder()
	h.PingHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			Status string `json:"status"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON response: %v\nbody: %s", err, rec.Body.String())
	}
	if payload.SubsonicResponse.Status != "ok" {
		t.Errorf("status = %q, want %q", payload.SubsonicResponse.Status, "ok")
	}
}
