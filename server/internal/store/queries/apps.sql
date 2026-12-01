-- name: ListAppsByProject :many
SELECT * FROM apps WHERE project_id = ? ORDER BY service, destination, id;

-- name: GetAppByConfig :one
SELECT * FROM apps WHERE project_id = ? AND config_path = ? AND destination = ?;

-- name: CreateApp :one
INSERT INTO apps (project_id, service, config_path, destination, kind, image, hostnames, roles, accessories, secret_names, version_path, source_shas, source_repo, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: UpdateAppConfig :exec
UPDATE apps
SET service = ?, kind = ?, image = ?, hostnames = ?, roles = ?, accessories = ?, secret_names = ?, version_path = ?, source_shas = ?, source_repo = ?, updated_at = ?
WHERE id = ?;

-- name: ListAppHosts :many
-- Every app's roles and accessories, of every project: the hosts Git lists.
SELECT roles, accessories FROM apps;

-- name: ClearPlacementsApp :exec
UPDATE placements SET app_id = NULL WHERE app_id = ?;

-- name: DeleteApp :exec
DELETE FROM apps WHERE id = ?;

-- name: GetApp :one
SELECT * FROM apps WHERE id = ?;

-- name: ListAppsOrdered :many
SELECT * FROM apps ORDER BY service, destination, id;
