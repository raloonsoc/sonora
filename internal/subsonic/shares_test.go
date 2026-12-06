package subsonic

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type sharePayload struct {
	ID          string     `json:"id"`
	URL         string     `json:"url"`
	Description string     `json:"description"`
	Username    string     `json:"username"`
	Created     time.Time  `json:"created"`
	Expires     *time.Time `json:"expires"`
	VisitCount  int        `json:"visitCount"`
	Entry       []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	} `json:"entry"`
}

type sharesPayload struct {
	SubsonicResponse struct {
		Shares struct {
			Share []sharePayload `json:"share"`
		} `json:"shares"`
	} `json:"subsonic-response"`
}

func decodeShares(t *testing.T, rec *httptest.ResponseRecorder) []sharePayload {
	t.Helper()

	var payload sharesPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}
	return payload.SubsonicResponse.Shares.Share
}

func TestCreateShareHandler_CreatesTrackShare(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Shared Song")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/createShare?u=alice&f=json&id="+track.ID.String()+"&description=Listen+to+this")
	rec := httptest.NewRecorder()
	h.CreateShareHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	shares := decodeShares(t, rec)
	if len(shares) != 1 {
		t.Fatalf("got %d shares, want 1", len(shares))
	}
	share := shares[0]
	if share.Username != "alice" {
		t.Errorf("username = %q, want alice", share.Username)
	}
	if share.Description != "Listen to this" {
		t.Errorf("description = %q", share.Description)
	}
	if share.URL != "http://example.com/share/"+share.ID {
		t.Errorf("url = %q, want derived share URL", share.URL)
	}
	if share.VisitCount != 0 {
		t.Errorf("visitCount = %d, want 0", share.VisitCount)
	}
	if len(share.Entry) != 1 || share.Entry[0].Title != "Shared Song" {
		t.Fatalf("entry = %+v, want the shared song", share.Entry)
	}

	stored, err := queries.GetShare(t.Context(), mustShareID(t, share.ID))
	if err != nil {
		t.Fatalf("loading stored share: %v", err)
	}
	if stored.UserID != alice.ID {
		t.Errorf("stored user = %v, want %v", stored.UserID, alice.ID)
	}
}

func TestCreateShareHandler_ExpandsAlbumAndPlaylistEntries(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Album Song")
	playlist, err := queries.CreatePlaylist(t.Context(), sqlc.CreatePlaylistParams{Name: "Mix", OwnerID: alice.ID})
	if err != nil {
		t.Fatalf("creating playlist: %v", err)
	}
	if _, err := queries.AddPlaylistTrack(t.Context(), sqlc.AddPlaylistTrackParams{
		PlaylistID: playlist.ID,
		TrackID:    track.ID,
		Position:   0,
	}); err != nil {
		t.Fatalf("adding playlist track: %v", err)
	}

	h := &Handler{Queries: queries}
	target := "/rest/createShare?u=alice&f=json&id=" + track.AlbumID.String() + "&id=" + playlist.ID.String()
	req := handlerRequest(t, queries, http.MethodGet, target)
	rec := httptest.NewRecorder()
	h.CreateShareHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	shares := decodeShares(t, rec)
	if len(shares) != 1 {
		t.Fatalf("got %d shares, want 1", len(shares))
	}
	if len(shares[0].Entry) != 1 || shares[0].Entry[0].ID != track.ID.String() {
		t.Fatalf("entry = %+v, want one deduplicated song", shares[0].Entry)
	}
}

func TestCreateShareHandler_MissingID(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/createShare?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.CreateShareHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestCreateShareHandler_UnknownEntry(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/createShare?u=alice&f=json&id=00000000-0000-0000-0000-000000000001")
	rec := httptest.NewRecorder()
	h.CreateShareHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestCreateShareHandler_InvalidExpires(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Song")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/createShare?u=alice&f=json&id="+track.ID.String()+"&expires=soon")
	rec := httptest.NewRecorder()
	h.CreateShareHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeGeneric)
}

func TestGetSharesHandler_NonAdminSeesOwnSharesOnly(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	bob := seedUser(t, queries, "bob", "pw")
	for _, user := range []sqlc.User{alice, bob} {
		if _, err := queries.CreateShare(t.Context(), sqlc.CreateShareParams{
			UserID:      user.ID,
			Description: user.Username + "'s share",
		}); err != nil {
			t.Fatalf("seeding share: %v", err)
		}
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getShares?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetSharesHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	shares := decodeShares(t, rec)
	if len(shares) != 1 || shares[0].Username != "alice" {
		t.Fatalf("shares = %+v, want only alice's share", shares)
	}
}

func TestGetSharesHandler_AdminSeesAllShares(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	seedAdminUser(t, queries, "admin", "pw")
	if _, err := queries.CreateShare(t.Context(), sqlc.CreateShareParams{UserID: alice.ID}); err != nil {
		t.Fatalf("seeding share: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getShares?u=admin&f=json")
	rec := httptest.NewRecorder()
	h.GetSharesHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if shares := decodeShares(t, rec); len(shares) != 1 || shares[0].Username != "alice" {
		t.Fatalf("shares = %+v, want alice's share", shares)
	}
}

func TestGetSharesHandler_UsesConfiguredPublicURL(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	share, err := queries.CreateShare(t.Context(), sqlc.CreateShareParams{UserID: alice.ID})
	if err != nil {
		t.Fatalf("seeding share: %v", err)
	}

	h := &Handler{Queries: queries, PublicURL: "https://music.example.com/"}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getShares?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetSharesHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	shares := decodeShares(t, rec)
	if len(shares) != 1 {
		t.Fatalf("got %d shares, want 1", len(shares))
	}
	if want := "https://music.example.com/share/" + share.ID.String(); shares[0].URL != want {
		t.Errorf("url = %q, want %q", shares[0].URL, want)
	}
}

func TestShareURLHonorsForwardedOrigin(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://internal:4533/rest/getShares", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "music.example.com, proxy.internal")

	h := &Handler{}
	if got, want := h.shareURL(req, "abc"), "https://music.example.com/share/abc"; got != want {
		t.Errorf("share url = %q, want %q", got, want)
	}
}

func TestUpdateShareHandler_OwnerUpdatesAndClearsExpiry(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	share, err := queries.CreateShare(t.Context(), sqlc.CreateShareParams{
		UserID:      alice.ID,
		Description: "Old",
		ExpiresAt:   pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatalf("seeding share: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/updateShare?u=alice&f=json&id="+share.ID.String()+"&description=New&expires=0")
	rec := httptest.NewRecorder()
	h.UpdateShareHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	stored, err := queries.GetShare(t.Context(), share.ID)
	if err != nil {
		t.Fatalf("loading share: %v", err)
	}
	if stored.Description != "New" {
		t.Errorf("description = %q, want New", stored.Description)
	}
	if stored.ExpiresAt.Valid {
		t.Errorf("expiresAt = %v, want cleared", stored.ExpiresAt.Time)
	}
}

func TestUpdateShareHandler_KeepsUnspecifiedFields(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	expires := time.Now().Add(time.Hour).Round(time.Millisecond)
	share, err := queries.CreateShare(t.Context(), sqlc.CreateShareParams{
		UserID:      alice.ID,
		Description: "Keep me",
		ExpiresAt:   pgtype.Timestamptz{Time: expires, Valid: true},
	})
	if err != nil {
		t.Fatalf("seeding share: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/updateShare?u=alice&f=json&id="+share.ID.String())
	rec := httptest.NewRecorder()
	h.UpdateShareHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	stored, err := queries.GetShare(t.Context(), share.ID)
	if err != nil {
		t.Fatalf("loading share: %v", err)
	}
	if stored.Description != "Keep me" || !stored.ExpiresAt.Valid {
		t.Errorf("share = %+v, want unchanged description and expiry", stored)
	}
}

func TestUpdateShareHandler_NotOwner(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "bob", "pw")
	share, err := queries.CreateShare(t.Context(), sqlc.CreateShareParams{UserID: alice.ID})
	if err != nil {
		t.Fatalf("seeding share: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/updateShare?u=bob&f=json&id="+share.ID.String()+"&description=Hijacked")
	rec := httptest.NewRecorder()
	h.UpdateShareHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestUpdateShareHandler_NotFound(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/updateShare?u=alice&f=json&id=00000000-0000-0000-0000-000000000001")
	rec := httptest.NewRecorder()
	h.UpdateShareHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestDeleteShareHandler_OwnerDeletes(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	share, err := queries.CreateShare(t.Context(), sqlc.CreateShareParams{UserID: alice.ID})
	if err != nil {
		t.Fatalf("seeding share: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/deleteShare?u=alice&f=json&id="+share.ID.String())
	rec := httptest.NewRecorder()
	h.DeleteShareHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if _, err := queries.GetShare(t.Context(), share.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetShare after delete: err = %v, want no rows", err)
	}
}

func TestDeleteShareHandler_NotOwner(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "bob", "pw")
	share, err := queries.CreateShare(t.Context(), sqlc.CreateShareParams{UserID: alice.ID})
	if err != nil {
		t.Fatalf("seeding share: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/deleteShare?u=bob&f=json&id="+share.ID.String())
	rec := httptest.NewRecorder()
	h.DeleteShareHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func mustShareID(t *testing.T, value string) pgtype.UUID {
	t.Helper()

	var id pgtype.UUID
	if err := id.Scan(value); err != nil {
		t.Fatalf("parsing UUID %q: %v", value, err)
	}
	return id
}
