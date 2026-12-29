-- name: UpsertExternalSong :one
INSERT INTO external_songs (source_id, artist, title, album, duration_seconds, format, bit_rate, cover_url)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (source_id) DO UPDATE SET
    artist = EXCLUDED.artist,
    title = EXCLUDED.title,
    album = EXCLUDED.album,
    duration_seconds = EXCLUDED.duration_seconds,
    format = EXCLUDED.format,
    bit_rate = EXCLUDED.bit_rate,
    cover_url = EXCLUDED.cover_url,
    updated_at = now()
RETURNING *;

-- name: GetExternalSong :one
SELECT * FROM external_songs
WHERE id = $1;

-- name: GetExternalSongByPath :one
SELECT id, cover_url FROM external_songs
WHERE path = $1 AND path != '';

-- name: QueueExternalSong :exec
UPDATE external_songs
SET state = 'queued', error = '', updated_at = now()
WHERE id = $1 AND state NOT IN ('queued', 'importing');

-- name: ClaimNextExternalSong :one
-- Newest first: the last song somebody pressed play on is the one they are
-- waiting for.
UPDATE external_songs
SET state = 'importing', updated_at = now()
WHERE id = (
    SELECT id FROM external_songs
    WHERE state = 'queued'
    ORDER BY updated_at DESC
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: RequeueInterruptedExternalSongs :exec
UPDATE external_songs
SET state = 'queued'
WHERE state = 'importing';

-- name: SetExternalSongPath :exec
-- A path belongs to one song, so any song that used it before loses it.
UPDATE external_songs
SET path = CASE WHEN id = sqlc.arg(id) THEN sqlc.arg(path)::text ELSE '' END
WHERE id = sqlc.arg(id) OR path = sqlc.arg(path)::text;

-- name: SetExternalSongReady :exec
UPDATE external_songs
SET state = 'ready', updated_at = now()
WHERE id = $1;

-- name: SetExternalSongFailed :exec
UPDATE external_songs
SET state = 'failed', error = $2, updated_at = now()
WHERE id = $1;

-- name: DeleteStaleExternalSongs :exec
DELETE FROM external_songs
WHERE state IN ('found', 'failed')
  AND updated_at < $1
  AND NOT EXISTS (
      SELECT 1 FROM starred_items
      WHERE starred_items.item_type = 'track' AND starred_items.item_id = external_songs.id
  );
