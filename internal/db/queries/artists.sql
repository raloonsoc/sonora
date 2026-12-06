-- name: GetArtist :one
SELECT * FROM artists
WHERE id = $1;

-- name: ListArtistsByIDs :many
SELECT * FROM artists
WHERE id = ANY($1::uuid[]);

-- name: GetArtistByName :one
SELECT * FROM artists
WHERE name = $1;

-- name: ListArtists :many
SELECT DISTINCT artists.* FROM artists
JOIN track_artists ON track_artists.artist_id = artists.id
ORDER BY name;

-- name: SearchArtists :many
SELECT DISTINCT artists.* FROM artists
JOIN track_artists ON track_artists.artist_id = artists.id
WHERE sqlc.arg(query)::text = ''
   OR artists.name ILIKE '%' || sqlc.arg(query)::text || '%'
ORDER BY artists.name, artists.id
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: CreateArtist :one
INSERT INTO artists (name)
VALUES ($1)
RETURNING *;

-- name: UpdateArtistImageURL :exec
UPDATE artists
SET image_url = $2
WHERE id = $1;

-- name: ListArtistsNeedingImage :many
SELECT DISTINCT artists.* FROM artists
JOIN track_artists ON track_artists.artist_id = artists.id
WHERE artists.image_checked_at IS NULL
  AND (
    sqlc.narg(after_name)::text IS NULL
    OR artists.name > sqlc.narg(after_name)::text
    OR (artists.name = sqlc.narg(after_name)::text AND artists.id > sqlc.narg(after_id)::uuid)
  )
ORDER BY artists.name, artists.id
LIMIT sqlc.arg(page_size);

-- name: SetArtistImage :exec
UPDATE artists
SET image_url = $2,
    image_checked_at = NOW()
WHERE id = $1;

-- name: DeleteArtist :exec
DELETE FROM artists
WHERE id = $1;

-- name: SetArtistDeezerID :exec
UPDATE artists
SET deezer_id = $2
WHERE id = $1;
