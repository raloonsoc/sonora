package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type chatPayload struct {
	SubsonicResponse struct {
		ChatMessages struct {
			Message []struct {
				Username string `json:"username"`
				Time     int64  `json:"time"`
				Message  string `json:"message"`
			} `json:"chatMessage"`
		} `json:"chatMessages"`
	} `json:"subsonic-response"`
}

func TestAddChatMessageHandler_CreatesMessage(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/addChatMessage?u=alice&f=json&message=hello+world")
	rec := httptest.NewRecorder()
	h.AddChatMessageHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	messages, err := queries.ListChatMessagesSince(t.Context(), pgtype.Timestamptz{Time: time.UnixMilli(0), Valid: true})
	if err != nil {
		t.Fatalf("listing messages: %v", err)
	}
	if len(messages) != 1 || messages[0].Message != "hello world" || messages[0].UserID != alice.ID {
		t.Fatalf("messages = %+v, want the created message", messages)
	}
}

func TestAddChatMessageHandler_MissingMessage(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/addChatMessage?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.AddChatMessageHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}

func TestAddChatMessageHandler_RequiresUser(t *testing.T) {
	queries := testQueries(t)

	h := &Handler{Queries: queries}
	req := httptest.NewRequest(http.MethodGet, "/rest/addChatMessage?f=json&message=hello", nil)
	rec := httptest.NewRecorder()
	h.AddChatMessageHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestGetChatMessagesHandler_ReturnsNewestFirst(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")
	seedUser(t, queries, "bob", "pw")

	first, err := queries.CreateChatMessage(t.Context(), sqlc.CreateChatMessageParams{UserID: alice.ID, Message: "first"})
	if err != nil {
		t.Fatalf("seeding message: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	if _, err := queries.CreateChatMessage(t.Context(), sqlc.CreateChatMessageParams{UserID: alice.ID, Message: "second"}); err != nil {
		t.Fatalf("seeding message: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getChatMessages?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetChatMessagesHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload chatPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}
	messages := payload.SubsonicResponse.ChatMessages.Message
	if len(messages) != 2 {
		t.Fatalf("got %d messages, want 2", len(messages))
	}
	if messages[0].Message != "second" || messages[1].Message != "first" {
		t.Errorf("messages = %+v, want newest first", messages)
	}
	if messages[0].Username != "alice" {
		t.Errorf("username = %q, want alice", messages[0].Username)
	}
	if messages[1].Time != first.CreatedAt.Time.UnixMilli() {
		t.Errorf("time = %d, want %d", messages[1].Time, first.CreatedAt.Time.UnixMilli())
	}
}

func TestGetChatMessagesHandler_SinceFiltersOlderMessages(t *testing.T) {
	queries := testQueries(t)
	alice := seedUser(t, queries, "alice", "pw")

	first, err := queries.CreateChatMessage(t.Context(), sqlc.CreateChatMessageParams{UserID: alice.ID, Message: "first"})
	if err != nil {
		t.Fatalf("seeding message: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	if _, err := queries.CreateChatMessage(t.Context(), sqlc.CreateChatMessageParams{UserID: alice.ID, Message: "second"}); err != nil {
		t.Fatalf("seeding message: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/getChatMessages?u=alice&f=json&since="+strconv.FormatInt(first.CreatedAt.Time.UnixMilli()+1, 10))
	rec := httptest.NewRecorder()
	h.GetChatMessagesHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload chatPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}
	messages := payload.SubsonicResponse.ChatMessages.Message
	if len(messages) != 1 || messages[0].Message != "second" {
		t.Fatalf("messages = %+v, want only the newer message", messages)
	}
}

func TestGetChatMessagesHandler_InvalidSince(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getChatMessages?u=alice&f=json&since=yesterday")
	rec := httptest.NewRecorder()
	h.GetChatMessagesHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeGeneric)
}
