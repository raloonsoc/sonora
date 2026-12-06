-- name: GetUser :one
SELECT * FROM users
WHERE id = $1;

-- name: GetUserByUsername :one
SELECT * FROM users
WHERE username = $1;

-- name: ListUsers :many
SELECT * FROM users
ORDER BY username;

-- name: CreateUser :one
INSERT INTO users (username, password_encrypted, password_subsonic_encrypted, is_admin)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: DeleteUser :exec
DELETE FROM users
WHERE id = $1;

-- name: UpdateUserPassword :exec
UPDATE users
SET password_encrypted = $2, password_subsonic_encrypted = $3
WHERE id = $1;

-- name: UpdateUserAdmin :exec
UPDATE users
SET is_admin = $2
WHERE id = $1;
