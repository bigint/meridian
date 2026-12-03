-- name: GetGlobalSecret :one
SELECT * FROM global_secrets WHERE name = ?;

-- name: PutGlobalSecret :exec
INSERT INTO global_secrets (name, nonce, ciphertext, updated_at) VALUES (?, ?, ?, ?)
ON CONFLICT (name) DO UPDATE SET nonce = excluded.nonce, ciphertext = excluded.ciphertext, updated_at = excluded.updated_at;

-- name: DeleteGlobalSecret :exec
DELETE FROM global_secrets WHERE name = ?;
