-- name: ListCurrentPlacementsByServer :many
-- What runs now, as Placement.current: every running container, else the
-- newest stopped one per service and role.
SELECT placements.id, placements.service_id, placements.container_id, placements.name, placements.kind,
  placements.service, placements.role, placements.image, placements.version,
  placements.state, placements.health, placements.started_at, placements.deployment_id
FROM placements
WHERE placements.server_id = sqlc.arg(server_id) AND (placements.state = 'running' OR NOT EXISTS (
  SELECT 1 FROM placements newer
  WHERE newer.server_id = placements.server_id AND newer.kind = placements.kind
    AND newer.service IS placements.service AND newer.role IS placements.role AND newer.id != placements.id
    AND (newer.state = 'running'
      OR COALESCE(newer.started_at, '') > COALESCE(placements.started_at, '')
      OR (COALESCE(newer.started_at, '') = COALESCE(placements.started_at, '') AND newer.id > placements.id))))
ORDER BY placements.service, placements.role, placements.name;

-- name: UpdateServerLocation :exec
UPDATE servers SET latitude = ?, longitude = ?, updated_at = ? WHERE id = ?;

-- name: ListEventsPage :many
SELECT events.id, events.action, events.subject_type, events.subject_id, events.details, events.created_at,
  users.name AS actor_name, users.email_address AS actor_email
FROM events LEFT JOIN users ON users.id = events.actor_id
WHERE (sqlc.arg(pattern) = '' OR (events.action LIKE sqlc.arg(pattern) ESCAPE '!'))
  AND (CAST(sqlc.arg(project_id) AS INTEGER) = 0
    OR (events.subject_type = 'Project' AND events.subject_id = sqlc.arg(project_id))
    OR (events.subject_type = 'Service' AND events.subject_id IN (
      SELECT services.id FROM services WHERE services.project_id = sqlc.arg(project_id))))
ORDER BY events.created_at DESC, events.id DESC
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: CountEvents :one
SELECT COUNT(*) FROM events
WHERE (sqlc.arg(pattern) = '' OR (events.action LIKE sqlc.arg(pattern) ESCAPE '!'))
  AND (CAST(sqlc.arg(project_id) AS INTEGER) = 0
    OR (events.subject_type = 'Project' AND events.subject_id = sqlc.arg(project_id))
    OR (events.subject_type = 'Service' AND events.subject_id IN (
      SELECT services.id FROM services WHERE services.project_id = sqlc.arg(project_id))));

-- name: JumpServices :many
SELECT id, name, CAST((name LIKE sqlc.arg(prefix) ESCAPE '!') AS INTEGER) AS prefixed FROM services
WHERE name LIKE sqlc.arg(pattern) ESCAPE '!'
ORDER BY prefixed DESC, length(name), name
LIMIT 8;

-- name: JumpServers :many
SELECT id, name, CAST((name LIKE sqlc.arg(prefix) ESCAPE '!') AS INTEGER) AS prefixed FROM servers
WHERE (name LIKE sqlc.arg(pattern) ESCAPE '!') OR (hostname LIKE sqlc.arg(pattern) ESCAPE '!')
ORDER BY prefixed DESC, length(name), name
LIMIT 8;

-- name: JumpProjects :many
SELECT id, name, CAST((name LIKE sqlc.arg(prefix) ESCAPE '!') AS INTEGER) AS prefixed FROM projects
WHERE name LIKE sqlc.arg(pattern) ESCAPE '!'
ORDER BY prefixed DESC, length(name), name
LIMIT 8;

-- name: GettingStarted :one
SELECT EXISTS (SELECT 1 FROM projects) AS has_projects,
  EXISTS (SELECT 1 FROM servers WHERE last_seen_at IS NOT NULL) AS has_reports,
  EXISTS (SELECT 1 FROM deployments) AS has_deploys;

-- name: CountRunningPerServer :many
-- How many containers run on each server, as its agent last reported.
SELECT server_id, COUNT(*) AS running FROM placements WHERE state = 'running' GROUP BY server_id;
