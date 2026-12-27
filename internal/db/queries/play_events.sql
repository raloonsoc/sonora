-- name: InsertPlayEvent :execrows
INSERT INTO play_events (
    user_id, track_id, title, artist_name, album_name,
    album_artist_name, genre, duration_seconds, played_at, client
)
VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, $9, $10
)
ON CONFLICT (user_id, track_id, played_at) DO NOTHING;

-- name: TopTracksForUser :many
SELECT
    title,
    artist_name,
    album_name,
    COUNT(*)::bigint AS play_count,
    COALESCE(SUM(duration_seconds), 0)::bigint AS total_seconds
FROM play_events
WHERE user_id = sqlc.arg(user_id)
  AND played_at >= sqlc.arg(from_time)
  AND played_at < sqlc.arg(to_time)
GROUP BY title, artist_name, album_name
ORDER BY play_count DESC, total_seconds DESC, title, artist_name, album_name
LIMIT sqlc.arg(row_limit);

-- name: TopArtistsForUser :many
SELECT
    artist_name,
    COUNT(*)::bigint AS play_count,
    COALESCE(SUM(duration_seconds), 0)::bigint AS total_seconds
FROM play_events
WHERE user_id = sqlc.arg(user_id)
  AND played_at >= sqlc.arg(from_time)
  AND played_at < sqlc.arg(to_time)
GROUP BY artist_name
ORDER BY play_count DESC, total_seconds DESC, artist_name
LIMIT sqlc.arg(row_limit);

-- name: TopAlbumsForUser :many
SELECT
    album_name,
    album_artist_name,
    COUNT(*)::bigint AS play_count,
    COALESCE(SUM(duration_seconds), 0)::bigint AS total_seconds
FROM play_events
WHERE user_id = sqlc.arg(user_id)
  AND played_at >= sqlc.arg(from_time)
  AND played_at < sqlc.arg(to_time)
GROUP BY album_name, album_artist_name
ORDER BY play_count DESC, total_seconds DESC, album_name, album_artist_name
LIMIT sqlc.arg(row_limit);

-- name: TopGenresForUser :many
SELECT
    genre::text AS genre,
    COUNT(*)::bigint AS play_count,
    COALESCE(SUM(duration_seconds), 0)::bigint AS total_seconds
FROM play_events
WHERE user_id = sqlc.arg(user_id)
  AND played_at >= sqlc.arg(from_time)
  AND played_at < sqlc.arg(to_time)
  AND genre IS NOT NULL
  AND genre != ''
GROUP BY genre
ORDER BY play_count DESC, total_seconds DESC, genre
LIMIT sqlc.arg(row_limit);

-- name: ListeningTotalsForUser :one
SELECT
    COUNT(*)::bigint AS play_count,
    COALESCE(SUM(duration_seconds), 0)::bigint AS total_seconds,
    COUNT(DISTINCT (title, artist_name, album_name))::bigint AS distinct_tracks,
    COUNT(DISTINCT artist_name)::bigint AS distinct_artists
FROM play_events
WHERE user_id = sqlc.arg(user_id)
  AND played_at >= sqlc.arg(from_time)
  AND played_at < sqlc.arg(to_time);

-- name: PlaysByDayForUser :many
SELECT
    (played_at AT TIME ZONE sqlc.arg(tz)::text)::date AS day,
    COUNT(*)::bigint AS play_count,
    COALESCE(SUM(duration_seconds), 0)::bigint AS total_seconds
FROM play_events
WHERE user_id = sqlc.arg(user_id)
  AND played_at >= sqlc.arg(from_time)
  AND played_at < sqlc.arg(to_time)
GROUP BY day
ORDER BY day;
