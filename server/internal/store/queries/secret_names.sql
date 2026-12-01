-- name: ListSecretNamesByProject :many
SELECT * FROM secret_names WHERE project_id = ? ORDER BY id;

-- name: CreateSecretName :exec
INSERT INTO secret_names (project_id, name, apps, created_at, updated_at)
VALUES (?, ?, ?, ?, ?);

-- name: UpdateSecretNameApps :exec
UPDATE secret_names SET apps = ?, updated_at = ? WHERE id = ?;

-- name: DeleteSecretName :exec
DELETE FROM secret_names WHERE id = ?;

-- name: DeleteSecretNamesByProject :exec
DELETE FROM secret_names WHERE project_id = ?;
