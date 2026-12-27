-- name: ListPlaylistTracks :many
SELECT * FROM playlist_tracks
WHERE playlist_id = $1
ORDER BY position;

-- name: AddPlaylistTrack :one
INSERT INTO playlist_tracks (playlist_id, track_id, position)
VALUES ($1, $2, $3)
RETURNING *;

-- name: RemovePlaylistTrack :exec
DELETE FROM playlist_tracks
WHERE playlist_id = $1 AND track_id = $2;

-- name: ClearPlaylistTracks :exec
DELETE FROM playlist_tracks
WHERE playlist_id = $1;

-- One statement, so a failed insert cannot leave the playlist half replaced.
-- New songs go after the old positions because a delete and an insert of the
-- same key would collide inside a single statement. There is no ON CONFLICT on
-- purpose: it would let two concurrent replacements merge into one list.
-- name: ReplacePlaylistTracks :one
WITH removed AS (
    DELETE FROM playlist_tracks
    WHERE playlist_id = sqlc.arg(playlist_id)
),
added AS (
    INSERT INTO playlist_tracks (playlist_id, track_id, position)
    SELECT sqlc.arg(playlist_id), song.id, (SELECT COALESCE(MAX(position), -1) FROM playlist_tracks WHERE playlist_id = sqlc.arg(playlist_id)) + song.ord::int
    FROM unnest(sqlc.arg(track_ids)::uuid[]) WITH ORDINALITY AS song(id, ord)
)
UPDATE playlists
SET updated_at = now()
WHERE playlists.id = sqlc.arg(playlist_id)
RETURNING *;
