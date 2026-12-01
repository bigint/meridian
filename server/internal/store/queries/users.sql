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
