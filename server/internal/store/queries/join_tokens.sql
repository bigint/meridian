-- name: CreateJoinToken :one
INSERT INTO join_tokens (digest, roles, expires_at, created_at) VALUES (?, ?, ?, ?)
RETURNING *;

-- name: GetJoinToken :one
SELECT * FROM join_tokens WHERE digest = ?;

-- name: UseJoinToken :execrows
UPDATE join_tokens SET used_at = ?, server_id = ? WHERE id = ? AND used_at IS NULL;
