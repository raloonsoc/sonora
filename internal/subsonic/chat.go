package subsonic

import (
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type chatMessagesSubsonicResponse struct {
	baseResponse
	ChatMessages chatMessagesElement `json:"chatMessages" xml:"chatMessages"`
}

type chatMessagesElement struct {
	ChatMessage []chatMessage `json:"chatMessage,omitempty" xml:"chatMessage"`
}

type chatMessage struct {
	Username string `json:"username" xml:"username,attr"`
	Time     int64  `json:"time" xml:"time,attr"`
	Message  string `json:"message" xml:"message,attr"`
}

func (h *Handler) GetChatMessagesHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := currentUser(w, r); !ok {
		return
	}

	since := int64(0)
	if sinceParam := param(r, "since"); sinceParam != "" {
		parsed, err := strconv.ParseInt(sinceParam, 10, 64)
		if err != nil || parsed < 0 {
			writeError(w, r, rest.CodeGeneric, "invalid since")
			return
		}
		since = parsed
	}

	messages, err := h.Queries.ListChatMessagesSince(r.Context(), pgtype.Timestamptz{
		Time:  time.UnixMilli(since),
		Valid: true,
	})
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	entries := make([]chatMessage, 0, len(messages))
	for _, message := range messages {
		entries = append(entries, chatMessage{
			Username: message.Username,
			Time:     message.CreatedAt.Time.UnixMilli(),
			Message:  message.Message,
		})
	}

	encodeResponse(w, r, chatMessagesSubsonicResponse{
		baseResponse: newBaseResponse(),
		ChatMessages: chatMessagesElement{ChatMessage: entries},
	})
}

func (h *Handler) AddChatMessageHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	message, ok := requiredParam(w, r, "message")
	if !ok {
		return
	}

	if _, err := h.Queries.CreateChatMessage(r.Context(), sqlc.CreateChatMessageParams{
		UserID:  user.ID,
		Message: message,
	}); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}
