-- name: ListPlacementsShown :many
-- The columns pages show, for deciding which rows a snapshot changes.
SELECT id, container_id, name, kind, service_id, service, role, image, version, state, health, started_at, deployment_id
FROM placements WHERE server_id = ?;

-- name: UpsertPlacement :exec
INSERT INTO placements (server_id, container_id, name, kind, service_id, service, role, image, version, state, health, started_at, deployment_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (server_id, container_id) DO UPDATE SET
  name = excluded.name, kind = excluded.kind, service_id = excluded.service_id, service = excluded.service,
  role = excluded.role, image = excluded.image, version = excluded.version,
  state = excluded.state, health = excluded.health, started_at = excluded.started_at,
  deployment_id = excluded.deployment_id;

-- name: DeletePlacement :exec
DELETE FROM placements WHERE server_id = ? AND container_id = ?;

-- name: DeletePlacementsOfServer :exec
DELETE FROM placements WHERE server_id = ?;

-- name: ServiceExists :one
SELECT EXISTS (SELECT 1 FROM services WHERE id = ?);
