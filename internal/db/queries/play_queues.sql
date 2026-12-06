-- name: GetPlayQueue :one
SELECT * FROM play_queues
WHERE user_id = $1;

-- name: UpsertPlayQueue :exec
INSERT INTO play_queues (user_id, current_track_id, current_index, position_ms, changed_by)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id) DO UPDATE
SET current_track_id = excluded.current_track_id,
    current_index = excluded.current_index,
    position_ms = excluded.position_ms,
    changed_by = excluded.changed_by,
    updated_at = now();

-- name: DeletePlayQueue :exec
DELETE FROM play_queues
WHERE user_id = $1;

-- name: ListPlayQueueTracks :many
SELECT track_id FROM play_queue_tracks
WHERE user_id = $1
ORDER BY position;

-- name: InsertPlayQueueTrack :exec
INSERT INTO play_queue_tracks (user_id, position, track_id)
VALUES ($1, $2, $3);

-- name: DeletePlayQueueTracks :exec
DELETE FROM play_queue_tracks
WHERE user_id = $1;
