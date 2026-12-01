-- name: CreateSession :one
INSERT INTO sessions (user_id, ip_address, user_agent, created_at, updated_at)
VALUES (?, ?, ?, ?, ?)
RETURNING *;

-- name: GetSession :one
SELECT * FROM sessions WHERE id = ?;

-- name: TouchSession :exec
UPDATE sessions SET updated_at = ? WHERE id = ?;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = ?;

-- name: DeleteOtherSessions :exec
DELETE FROM sessions WHERE user_id = ? AND id <> ?;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE updated_at < sqlc.arg(idle_before) OR created_at < sqlc.arg(started_before);
