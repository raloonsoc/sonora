-- name: CreateChatMessage :one
INSERT INTO chat_messages (user_id, message)
VALUES ($1, $2)
RETURNING *;

-- name: ListChatMessagesSince :many
SELECT chat_messages.*, users.username
FROM chat_messages
JOIN users ON users.id = chat_messages.user_id
WHERE chat_messages.created_at > $1
ORDER BY chat_messages.created_at DESC;
