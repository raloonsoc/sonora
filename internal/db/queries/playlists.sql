-- name: GetPlaylist :one
SELECT * FROM playlists
WHERE id = $1;

-- name: ListPlaylistsByOwner :many
SELECT
    playlists.*,
    COUNT(playlist_tracks.track_id)::int AS song_count,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds
FROM playlists
LEFT JOIN playlist_tracks ON playlist_tracks.playlist_id = playlists.id
LEFT JOIN tracks ON tracks.id = playlist_tracks.track_id
WHERE playlists.owner_id = $1
GROUP BY playlists.id
ORDER BY playlists.name;

-- name: CreatePlaylist :one
INSERT INTO playlists (name, owner_id, public)
VALUES ($1, $2, $3)
RETURNING *;

-- Positions may have gaps because deleting a track cascades, so indexes are
-- ordinals; one statement so a failed insert leaves the playlist untouched.
-- name: UpdatePlaylist :one
WITH ordered AS (
    SELECT position, ROW_NUMBER() OVER (ORDER BY position) - 1 AS idx
    FROM playlist_tracks
    WHERE playlist_id = sqlc.arg(id)
),
removed AS (
    DELETE FROM playlist_tracks
    WHERE playlist_id = sqlc.arg(id)
      AND position IN (SELECT ordered.position FROM ordered WHERE ordered.idx = ANY(sqlc.arg(remove_indexes)::int[]))
),
added AS (
    INSERT INTO playlist_tracks (playlist_id, track_id, position)
    SELECT sqlc.arg(id), song.id, (SELECT COALESCE(MAX(position), -1) FROM playlist_tracks WHERE playlist_id = sqlc.arg(id)) + song.ord::int
    FROM unnest(sqlc.arg(add_track_ids)::uuid[]) WITH ORDINALITY AS song(id, ord)
)
UPDATE playlists
SET name = COALESCE(sqlc.narg(name), name),
    public = COALESCE(sqlc.narg(public), public),
    updated_at = now()
WHERE playlists.id = sqlc.arg(id)
RETURNING *;

-- name: DeletePlaylist :exec
DELETE FROM playlists
WHERE id = $1;
