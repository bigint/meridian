-- name: UpsertSecretValue :exec
INSERT INTO secret_values (project_id, name, nonce, ciphertext, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (project_id, name) DO UPDATE SET nonce = excluded.nonce, ciphertext = excluded.ciphertext, updated_at = excluded.updated_at;

-- name: GetSecretValues :many
SELECT * FROM secret_values WHERE project_id = ? AND name IN (sqlc.slice('names')) ORDER BY name;

-- name: DeleteSecretValue :exec
DELETE FROM secret_values WHERE project_id = ? AND name = ?;

-- name: ListSecretValueNames :many
SELECT project_id, name FROM secret_values ORDER BY project_id, name;
