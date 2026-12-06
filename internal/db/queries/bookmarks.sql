-- name: ListBookmarksByUser :many
SELECT * FROM bookmarks
WHERE user_id = $1
ORDER BY created_at DESC;

-- name: UpsertBookmark :one
INSERT INTO bookmarks (user_id, track_id, position_ms, comment)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, track_id) DO UPDATE
SET position_ms = excluded.position_ms,
    comment = excluded.comment,
    updated_at = now()
RETURNING *;

-- name: DeleteBookmark :exec
DELETE FROM bookmarks
WHERE user_id = $1 AND track_id = $2;
