-- name: GetAlbum :one
SELECT * FROM albums
WHERE id = $1;

-- name: ListAlbumsByIDs :many
SELECT * FROM albums
WHERE id = ANY($1::uuid[]);

-- name: GetAlbumWithStats :one
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
LEFT JOIN tracks ON tracks.album_id = albums.id
WHERE albums.id = $1
GROUP BY albums.id;

-- name: GetAlbumByTitleAndArtist :one
SELECT * FROM albums
WHERE title = $1 AND artist_id = $2;

-- name: ListAlbumsByArtist :many
SELECT * FROM albums
WHERE artist_id = $1
ORDER BY release_year, title;

-- name: CountAlbumsByArtistIDs :many
SELECT artist_id, COUNT(*)::int AS album_count
FROM albums
WHERE artist_id = ANY($1::uuid[])
GROUP BY artist_id;

-- name: SearchAlbums :many
SELECT DISTINCT albums.* FROM albums
JOIN artists ON artists.id = albums.artist_id
WHERE sqlc.arg(query)::text = ''
   OR albums.title ILIKE '%' || sqlc.arg(query)::text || '%'
   OR artists.name ILIKE '%' || sqlc.arg(query)::text || '%'
ORDER BY albums.title, albums.id
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: ListAlbumsAlphabetical :many
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
LEFT JOIN tracks ON tracks.album_id = albums.id
GROUP BY albums.id
ORDER BY albums.title
LIMIT $1 OFFSET $2;

-- name: ListAlbumsNewest :many
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
LEFT JOIN tracks ON tracks.album_id = albums.id
GROUP BY albums.id
ORDER BY albums.created_at DESC
LIMIT $1 OFFSET $2;

-- name: UpdateAlbumCoverArt :exec
UPDATE albums
SET cover_art_path = $2
WHERE id = $1;

-- name: UpdateAlbumReleaseYear :exec
UPDATE albums
SET release_year = $2
WHERE id = $1;

-- name: CreateAlbum :one
INSERT INTO albums (title, artist_id, release_year, cover_art_path)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: DeleteAlbum :exec
DELETE FROM albums
WHERE id = $1;

-- name: GetLibraryLastModified :one
SELECT COALESCE(MAX(created_at), NOW())::timestamptz AS last_modified
FROM albums;

-- name: ListAlbumsRandom :many
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
LEFT JOIN tracks ON tracks.album_id = albums.id
GROUP BY albums.id
ORDER BY random()
LIMIT $1 OFFSET $2;

-- name: ListAlbumsHighestRated :many
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
JOIN ratings
    ON ratings.item_type = 'album'
    AND ratings.item_id = albums.id
    AND ratings.user_id = $1
LEFT JOIN tracks ON tracks.album_id = albums.id
GROUP BY albums.id, ratings.rating
ORDER BY ratings.rating DESC, albums.title
LIMIT $2 OFFSET $3;

-- name: ListAlbumsFrequent :many
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
LEFT JOIN tracks ON tracks.album_id = albums.id
GROUP BY albums.id
ORDER BY COALESCE(SUM(tracks.play_count), 0) DESC, albums.title
LIMIT $1 OFFSET $2;

-- name: ListAlbumsRecent :many
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
LEFT JOIN tracks ON tracks.album_id = albums.id
GROUP BY albums.id
ORDER BY MAX(tracks.last_played_at) DESC NULLS LAST, albums.title
LIMIT $1 OFFSET $2;

-- name: ListAlbumsAlphabeticalByArtist :many
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
JOIN artists ON artists.id = albums.artist_id
LEFT JOIN tracks ON tracks.album_id = albums.id
GROUP BY albums.id, artists.name
ORDER BY artists.name, albums.title
LIMIT $1 OFFSET $2;

-- name: ListAlbumsStarred :many
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
JOIN starred_items
    ON starred_items.item_type = 'album'
    AND starred_items.item_id = albums.id
    AND starred_items.user_id = $1
LEFT JOIN tracks ON tracks.album_id = albums.id
GROUP BY albums.id, starred_items.starred_at
ORDER BY starred_items.starred_at DESC
LIMIT $2 OFFSET $3;

-- name: ListAlbumsByYear :many
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
LEFT JOIN tracks ON tracks.album_id = albums.id
WHERE albums.release_year BETWEEN $1 AND $2
GROUP BY albums.id
ORDER BY albums.release_year DESC, albums.title
LIMIT $3 OFFSET $4;

-- name: ListAlbumsByGenre :many
SELECT
    albums.*,
    COALESCE(SUM(tracks.duration_seconds), 0)::int AS duration_seconds,
    COALESCE(SUM(tracks.play_count), 0)::int AS play_count,
    COUNT(tracks.id)::int AS song_count,
    COALESCE(MODE() WITHIN GROUP (ORDER BY tracks.genre), '')::text AS genre
FROM albums
LEFT JOIN tracks ON tracks.album_id = albums.id
WHERE EXISTS (
    SELECT 1 FROM tracks AS genre_tracks
    WHERE genre_tracks.album_id = albums.id AND genre_tracks.genre = $1
)
GROUP BY albums.id
ORDER BY albums.title
LIMIT $2 OFFSET $3;

-- name: GetAlbumByTitleInDirectory :one
SELECT albums.* FROM albums
JOIN tracks ON tracks.album_id = albums.id
WHERE albums.title = sqlc.arg(title)
  AND regexp_replace(tracks.path, '/[^/]*$', '') = sqlc.arg(dir)::text
  AND (albums.release_year IS NULL
       OR sqlc.narg(release_year)::int IS NULL
       OR albums.release_year = sqlc.narg(release_year)::int)
LIMIT 1;

-- name: UpdateAlbumArtist :exec
UPDATE albums
SET artist_id = $2
WHERE id = $1;

-- name: MoveAlbumContents :exec
WITH moved AS (
    UPDATE tracks
    SET album_id = sqlc.arg(to_album_id)
    WHERE album_id = sqlc.arg(from_album_id)
)
UPDATE albums
SET cover_art_path = CASE WHEN albums.cover_art_path = '' THEN source.cover_art_path ELSE albums.cover_art_path END,
    release_year = COALESCE(albums.release_year, source.release_year)
FROM albums AS source
WHERE albums.id = sqlc.arg(to_album_id)
  AND source.id = sqlc.arg(from_album_id);

-- name: SetAlbumArtistToMostFrequent :exec
UPDATE albums
SET artist_id = (
    SELECT tracks.artist_id FROM tracks
    WHERE tracks.album_id = albums.id
    GROUP BY tracks.artist_id
    ORDER BY COUNT(*) DESC, MIN(tracks.disc_number * 10000 + tracks.track_number)
    LIMIT 1
)
WHERE albums.id = $1
  AND EXISTS (SELECT 1 FROM tracks WHERE tracks.album_id = albums.id);

-- name: DeleteAlbumsWithoutTracks :exec
DELETE FROM albums
WHERE albums.id = ANY(sqlc.arg(ids)::uuid[])
  AND NOT EXISTS (SELECT 1 FROM tracks WHERE tracks.album_id = albums.id);

-- name: DeleteAllAlbumsWithoutTracks :exec
DELETE FROM albums
WHERE NOT EXISTS (SELECT 1 FROM tracks WHERE tracks.album_id = albums.id);

-- name: ListAlbumTitlesByTrackArtist :many
SELECT albums.title FROM albums
JOIN tracks ON tracks.album_id = albums.id
JOIN track_artists ON track_artists.track_id = tracks.id
WHERE track_artists.artist_id = sqlc.arg(artist_id)
GROUP BY albums.title
ORDER BY bool_or(albums.artist_id = sqlc.arg(artist_id)) DESC, albums.title
LIMIT sqlc.arg(row_limit);
