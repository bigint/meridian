-- name: CreateSession :one
INSERT INTO sessions (user_id, created_at, updated_at, user_agent, ip)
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

-- name: ListSessionsOfUser :many
SELECT * FROM sessions WHERE user_id = ? ORDER BY updated_at DESC, id DESC;

-- name: DeleteSessionOfUser :execrows
DELETE FROM sessions WHERE id = ? AND user_id = ?;
