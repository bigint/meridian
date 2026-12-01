-- name: ListPlacementsShown :many
-- The columns pages show, for deciding which rows a snapshot changes.
SELECT id, container_id, name, kind, app_id, service, role, destination, image, version, state, health, started_at
FROM placements WHERE server_id = ?;

-- name: UpsertPlacement :exec
INSERT INTO placements (server_id, container_id, name, kind, app_id, service, role, destination, image, version, state, health, started_at, observed_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (server_id, container_id) DO UPDATE SET
  name = excluded.name, kind = excluded.kind, app_id = excluded.app_id, service = excluded.service,
  role = excluded.role, destination = excluded.destination, image = excluded.image, version = excluded.version,
  state = excluded.state, health = excluded.health, started_at = excluded.started_at, observed_at = excluded.observed_at;

-- name: DeletePlacement :exec
DELETE FROM placements WHERE server_id = ? AND container_id = ?;

-- name: DeletePlacementsOfServer :exec
DELETE FROM placements WHERE server_id = ?;

-- name: ListAppsForServices :many
-- Apps whose service is one of these, oldest first, to name a snapshot's containers.
SELECT id, service, destination FROM apps WHERE service IN (sqlc.slice('services')) ORDER BY id;

-- name: ListAssignedAppIDsOnServer :many
SELECT DISTINCT app_id FROM assignments WHERE server_id = ?;
