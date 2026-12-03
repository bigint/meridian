-- name: CreateEvent :exec
INSERT INTO events (actor_id, action, subject_type, subject_id, details, created_at)
VALUES (?, ?, ?, ?, ?, ?);

