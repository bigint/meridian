-- name: GetService :one
SELECT services.*, projects.name AS project_name FROM services JOIN projects ON projects.id = services.project_id
WHERE services.id = ?;

-- name: ListServicesOfProject :many
SELECT * FROM services WHERE project_id = ? ORDER BY name, id;

-- name: ListAllServices :many
SELECT services.*, projects.name AS project_name FROM services JOIN projects ON projects.id = services.project_id
ORDER BY projects.name, services.name, services.id;

-- name: ListServicesOnServer :many
SELECT * FROM services WHERE server_id = ? ORDER BY id;

-- name: CreateService :one
INSERT INTO services (project_id, name, settings, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
RETURNING *;

-- name: SetServiceSettings :exec
UPDATE services SET settings = ?, draft = NULL, updated_at = ? WHERE id = ?;

-- name: SetServiceDraft :exec
UPDATE services SET draft = ?, updated_at = ? WHERE id = ?;

-- name: PlaceService :exec
UPDATE services SET server_id = ?, domain = ?, updated_at = ? WHERE id = ?;

-- name: SetServiceHead :exec
UPDATE services SET last_head = ?, updated_at = ? WHERE id = ?;

-- name: PauseAutoDeploy :exec
UPDATE services SET auto_deploy_paused_at = ?, updated_at = ? WHERE id = ?;

-- name: ResumeAutoDeploy :exec
UPDATE services SET auto_deploy_paused_at = NULL, updated_at = ? WHERE id = ?;

-- name: TouchServiceVariables :exec
UPDATE services SET variables_changed_at = ?, updated_at = ? WHERE id = ?;

-- name: DeleteService :exec
DELETE FROM services WHERE id = ?;

-- name: ListAutoDeployServices :many
-- Repo services with auto-deploy on and not paused by a rollback.
SELECT * FROM services
WHERE auto_deploy_paused_at IS NULL
  AND json_extract(settings, '$.source.kind') = 'repo'
  AND json_extract(settings, '$.auto_deploy') = 1
ORDER BY id;

-- name: ListServicesByRepoBranch :many
SELECT * FROM services
WHERE json_extract(settings, '$.source.repo') = CAST(sqlc.arg(repo) AS TEXT)
  AND json_extract(settings, '$.source.branch') = CAST(sqlc.arg(branch) AS TEXT)
ORDER BY id;
