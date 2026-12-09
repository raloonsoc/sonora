-- name: GetTrack :one
SELECT * FROM tracks
WHERE id = $1;

-- name: GetTrackByPath :one
SELECT * FROM tracks
WHERE path = $1;

-- name: GetTrackByFingerprint :one
SELECT * FROM tracks
WHERE md5(fingerprint) = md5(sqlc.arg(fingerprint)::text) AND fingerprint != '';

-- name: ListTrackPaths :many
SELECT path FROM tracks;

-- name: ListTracksByIDs :many
SELECT * FROM tracks
WHERE id = ANY($1::uuid[]);

-- name: ListTracksByAlbum :many
SELECT * FROM tracks
WHERE album_id = $1
ORDER BY disc_number, track_number;

-- name: ListTracksByArtist :many
SELECT * FROM tracks
WHERE artist_id = $1
ORDER BY title;

-- name: SearchTracks :many
SELECT DISTINCT tracks.* FROM tracks
JOIN albums ON albums.id = tracks.album_id
LEFT JOIN track_artists ON track_artists.track_id = tracks.id
LEFT JOIN artists ON artists.id = track_artists.artist_id
WHERE sqlc.arg(query)::text = ''
   OR tracks.title ILIKE '%' || sqlc.arg(query)::text || '%'
   OR albums.title ILIKE '%' || sqlc.arg(query)::text || '%'
   OR artists.name ILIKE '%' || sqlc.arg(query)::text || '%'
ORDER BY tracks.title, tracks.id
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: SearchTracksByTitle :many
SELECT * FROM tracks
WHERE title ILIKE '%' || sqlc.arg(query)::text || '%'
ORDER BY title, id
LIMIT sqlc.arg(row_limit);

-- name: ListGenres :many
SELECT genre, COUNT(*) AS song_count, COUNT(DISTINCT album_id) AS album_count
FROM tracks
WHERE genre != ''
GROUP BY genre
ORDER BY genre;

-- name: CreateTrack :one
INSERT INTO tracks (
    title, album_id, artist_id, genre, track_number, disc_number,
    duration_seconds, path, format, replay_gain_track_db,
    bit_depth, sample_rate, channels, bit_rate, size_bytes, fingerprint
)
VALUES (
    $1, $2, $3, $4, $5, $6,
    $7, $8, $9, $10,
    $11, $12, $13, $14, $15, $16
)
RETURNING *;

-- name: DeleteTrack :exec
DELETE FROM tracks
WHERE id = $1;

-- name: DeleteTrackByPath :one
DELETE FROM tracks
WHERE path = $1
RETURNING album_id;

-- name: ScrobbleTrack :exec
UPDATE tracks
SET play_count = play_count + 1,
    last_played_at = COALESCE(sqlc.narg(played_at), NOW())
WHERE id = sqlc.arg(id);

-- name: ListRandomTracks :many
SELECT tracks.*
FROM tracks
JOIN albums ON albums.id = tracks.album_id
WHERE (sqlc.narg(genre)::text IS NULL OR tracks.genre = sqlc.narg(genre)::text)
  AND (sqlc.narg(from_year)::int IS NULL OR albums.release_year >= sqlc.narg(from_year)::int)
  AND (sqlc.narg(to_year)::int IS NULL OR albums.release_year <= sqlc.narg(to_year)::int)
ORDER BY random()
LIMIT $1;

-- name: ListTracksByGenre :many
SELECT * FROM tracks
WHERE genre = $1
ORDER BY title
LIMIT $2 OFFSET $3;
