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

-- name: ListAllSecretNames :many
SELECT * FROM secret_names ORDER BY project_id, name;

-- name: GetSecretName :one
SELECT * FROM secret_names WHERE id = ?;

-- name: GetSecretNameByName :one
SELECT * FROM secret_names WHERE project_id = ? AND name = ?;

-- name: AddSecretName :one
INSERT INTO secret_names (project_id, name, apps, created_at, updated_at)
VALUES (?, ?, '[]', ?, ?)
RETURNING *;

-- name: MarkSecretSet :exec
UPDATE secret_names SET last_set_at = ?, updated_at = ? WHERE id = ?;
