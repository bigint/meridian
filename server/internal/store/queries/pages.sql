-- name: GetAppWithProject :one
SELECT apps.*, projects.name AS project_name, projects.repo_full_name
FROM apps JOIN projects ON projects.id = apps.project_id
WHERE apps.id = ?;

-- name: ListReleasesByApp :many
SELECT id, version, commit_sha, author, committed_at, message FROM releases
WHERE app_id = ? ORDER BY committed_at DESC, id DESC LIMIT ?;

-- name: ListCurrentPlacementsByServer :many
-- What runs now, as Placement.current: every running container, else the
-- newest stopped one per service, role and destination.
SELECT placements.id, placements.app_id, placements.container_id, placements.name, placements.kind,
  placements.service, placements.role, placements.destination, placements.image, placements.version,
  placements.state, placements.health, placements.started_at, placements.observed_at
FROM placements
WHERE placements.server_id = sqlc.arg(server_id) AND (placements.state = 'running' OR NOT EXISTS (
  SELECT 1 FROM placements newer
  WHERE newer.server_id = placements.server_id AND newer.kind = placements.kind
    AND newer.service IS placements.service AND newer.role IS placements.role
    AND newer.destination = placements.destination AND newer.id != placements.id
    AND (newer.state = 'running'
      OR COALESCE(newer.started_at, '') > COALESCE(placements.started_at, '')
      OR (COALESCE(newer.started_at, '') = COALESCE(placements.started_at, '') AND newer.id > placements.id))))
ORDER BY placements.service, placements.role, placements.name;

-- name: ListAccessoryPlacements :many
-- Accessory containers of these services, running ones first.
SELECT server_id, service, state FROM placements
WHERE kind = 'accessory' AND service IN (sqlc.slice('services'))
ORDER BY state = 'running' DESC, id;

-- name: ListServersByHosts :many
-- hostnames and names are the same list: sqlc fills in only the first use of a
-- slice, so each IN needs its own.
SELECT * FROM servers WHERE hostname IN (sqlc.slice('hostnames')) OR name IN (sqlc.slice('names')) ORDER BY id;

-- name: UpdateServerLocation :exec
UPDATE servers SET latitude = ?, longitude = ?, updated_at = ? WHERE id = ?;

-- name: ListEventsPage :many
SELECT events.id, events.action, events.subject_type, events.subject_id, events.details, events.created_at,
  users.name AS actor_name, users.email_address AS actor_email
FROM events LEFT JOIN users ON users.id = events.actor_id
WHERE sqlc.arg(pattern) = '' OR (events.action LIKE sqlc.arg(pattern) ESCAPE '!')
ORDER BY events.created_at DESC, events.id DESC
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: CountEvents :one
SELECT COUNT(*) FROM events
WHERE sqlc.arg(pattern) = '' OR (events.action LIKE sqlc.arg(pattern) ESCAPE '!');

-- name: JumpApps :many
SELECT id, service, destination, CAST((service LIKE sqlc.arg(prefix) ESCAPE '!') AS INTEGER) AS prefixed FROM apps
WHERE kind != 'accessories' AND ((service LIKE sqlc.arg(pattern) ESCAPE '!') OR (destination LIKE sqlc.arg(pattern) ESCAPE '!'))
ORDER BY prefixed DESC, length(service) + length(destination), service, destination
LIMIT 8;

-- name: JumpServers :many
SELECT id, name, CAST((name LIKE sqlc.arg(prefix) ESCAPE '!') AS INTEGER) AS prefixed FROM servers
WHERE (name LIKE sqlc.arg(pattern) ESCAPE '!') OR (hostname LIKE sqlc.arg(pattern) ESCAPE '!')
ORDER BY prefixed DESC, length(name), name
LIMIT 8;

-- name: JumpProjects :many
SELECT id, name, CAST((name LIKE sqlc.arg(prefix) ESCAPE '!') AS INTEGER) AS prefixed FROM projects
WHERE (name LIKE sqlc.arg(pattern) ESCAPE '!') OR (repo_full_name LIKE sqlc.arg(pattern) ESCAPE '!')
ORDER BY prefixed DESC, length(name), name
LIMIT 8;

-- name: ListLatestReleaseInfo :many
-- The newest release of every app, with its author and message.
SELECT id, app_id, version, commit_sha, author, committed_at, message FROM releases
WHERE releases.id = (SELECT r.id FROM releases r WHERE r.app_id = releases.app_id ORDER BY r.committed_at DESC, r.id DESC LIMIT 1);

-- name: GettingStarted :one
SELECT EXISTS (SELECT 1 FROM projects) AS has_projects,
  EXISTS (SELECT 1 FROM servers WHERE last_seen_at IS NOT NULL) AS has_reports,
  EXISTS (SELECT 1 FROM deploys) AS has_deploys;
