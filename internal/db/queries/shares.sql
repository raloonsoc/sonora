-- name: CreateShare :one
INSERT INTO shares (user_id, description, expires_at)
VALUES ($1, $2, $3)
RETURNING *;

-- name: AddShareEntry :exec
INSERT INTO share_entries (share_id, position, item_type, item_id)
VALUES ($1, $2, $3, $4)
ON CONFLICT DO NOTHING;

-- name: GetShare :one
SELECT * FROM shares
WHERE id = $1;

-- name: GetActiveShare :one
SELECT * FROM shares
WHERE id = $1
  AND (expires_at IS NULL OR expires_at > now());

-- name: ListSharesByOwner :many
SELECT shares.*, users.username
FROM shares
JOIN users ON users.id = shares.user_id
WHERE shares.user_id = $1
ORDER BY shares.created_at DESC;

-- name: ListAllShares :many
SELECT shares.*, users.username
FROM shares
JOIN users ON users.id = shares.user_id
ORDER BY shares.created_at DESC;

-- name: ListShareTracks :many
WITH candidates AS (
    SELECT tracks.id AS track_id,
           share_entries.position AS entry_position,
           tracks.disc_number,
           tracks.track_number,
           0 AS item_position
    FROM share_entries
    JOIN tracks ON share_entries.item_type = 'track' AND tracks.id = share_entries.item_id
    WHERE share_entries.share_id = $1
    UNION ALL
    SELECT tracks.id,
           share_entries.position,
           tracks.disc_number,
           tracks.track_number,
           0
    FROM share_entries
    JOIN tracks ON share_entries.item_type = 'album' AND tracks.album_id = share_entries.item_id
    WHERE share_entries.share_id = $1
    UNION ALL
    SELECT tracks.id,
           share_entries.position,
           0,
           0,
           playlist_tracks.position
    FROM share_entries
    JOIN playlist_tracks ON share_entries.item_type = 'playlist' AND playlist_tracks.playlist_id = share_entries.item_id
    JOIN tracks ON tracks.id = playlist_tracks.track_id
    WHERE share_entries.share_id = $1
),
deduped AS (
    SELECT DISTINCT ON (track_id)
           track_id, entry_position, disc_number, track_number, item_position
    FROM candidates
    ORDER BY track_id, entry_position, item_position, disc_number, track_number
)
SELECT tracks.*
FROM deduped
JOIN tracks ON tracks.id = deduped.track_id
ORDER BY deduped.entry_position, deduped.disc_number, deduped.track_number, deduped.item_position;

-- name: UpdateShare :execrows
UPDATE shares
SET description = $2,
    expires_at = $3
WHERE id = $1;

-- name: DeleteShare :execrows
DELETE FROM shares
WHERE id = $1;

-- name: RecordShareVisit :exec
UPDATE shares
SET visit_count = visit_count + 1,
    last_visited_at = now()
WHERE id = $1;

-- name: ShareContainsTrack :one
SELECT EXISTS (
    SELECT 1
    FROM shares
    JOIN share_entries ON share_entries.share_id = shares.id
    WHERE shares.id = $1
      AND (shares.expires_at IS NULL OR shares.expires_at > now())
      AND (
          (share_entries.item_type = 'track' AND share_entries.item_id = $2)
          OR (share_entries.item_type = 'album' AND EXISTS (
              SELECT 1 FROM tracks
              WHERE tracks.id = $2 AND tracks.album_id = share_entries.item_id
          ))
          OR (share_entries.item_type = 'playlist' AND EXISTS (
              SELECT 1 FROM playlist_tracks
              WHERE playlist_tracks.track_id = $2
                AND playlist_tracks.playlist_id = share_entries.item_id
          ))
      )
) AS contains_track;
