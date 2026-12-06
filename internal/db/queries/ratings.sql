-- name: SetRating :exec
INSERT INTO ratings (user_id, item_type, item_id, rating, updated_at)
VALUES ($1, $2, $3, $4, now())
ON CONFLICT (user_id, item_type, item_id)
DO UPDATE SET rating = EXCLUDED.rating, updated_at = now();

-- name: RemoveRating :exec
DELETE FROM ratings
WHERE user_id = $1 AND item_type = $2 AND item_id = $3;

-- name: GetRating :one
SELECT rating FROM ratings
WHERE user_id = $1 AND item_type = $2 AND item_id = $3;

-- name: ListRatingsByType :many
SELECT item_id, rating FROM ratings
WHERE user_id = $1 AND item_type = $2;
