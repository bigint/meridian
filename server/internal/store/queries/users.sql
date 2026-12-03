-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email_address = ?;

-- name: GetUser :one
SELECT * FROM users WHERE id = ?;

-- name: CreateUser :one
INSERT INTO users (name, email_address, password_digest, created_at, updated_at)
VALUES (?, ?, ?, ?, ?)
RETURNING *;

-- name: UpdateUser :one
UPDATE users SET name = ?, email_address = ?, updated_at = ? WHERE id = ?
RETURNING *;

-- name: UpdateUserPassword :exec
UPDATE users SET password_digest = ?, updated_at = ? WHERE id = ?;

-- name: ListUsers :many
SELECT * FROM users ORDER BY created_at, id;

-- name: DeleteUser :execrows
DELETE FROM users WHERE id = ?;
