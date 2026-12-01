-- name: GetAccount :one
SELECT * FROM accounts ORDER BY id LIMIT 1;

-- name: CreateAccount :one
INSERT INTO accounts (created_at, updated_at) VALUES (?, ?)
RETURNING *;

-- name: UpdateAccount :exec
UPDATE accounts SET location_name = ?, latitude = ?, longitude = ?, updated_at = ?
WHERE id = ?;
