-- name: CreateEvent :exec
INSERT INTO events (actor_id, action, subject_type, subject_id, details, created_at)
VALUES (?, ?, ?, ?, ?, ?);


-- name: EventsPerDay :many
SELECT CAST(substr(created_at, 1, 10) AS TEXT) AS day, COUNT(*) AS n FROM events
WHERE created_at >= sqlc.arg(since) GROUP BY day ORDER BY day;

-- name: EventsByKind :many
-- The kind is the action's prefix: "deployment" for "deployment.queued".
SELECT CAST(CASE WHEN instr(action, '.') > 0 THEN substr(action, 1, instr(action, '.') - 1) ELSE action END AS TEXT) AS kind,
  COUNT(*) AS n
FROM events WHERE created_at >= sqlc.arg(since) GROUP BY kind ORDER BY n DESC, kind LIMIT 20;

-- name: EventsTopActors :many
SELECT events.actor_id, users.name AS actor_name, users.email_address AS actor_email, COUNT(*) AS n
FROM events LEFT JOIN users ON users.id = events.actor_id
WHERE events.created_at >= sqlc.arg(since) GROUP BY events.actor_id ORDER BY n DESC LIMIT 10;
