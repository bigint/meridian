-- name: GetGlobalSecret :one
SELECT * FROM global_secrets WHERE name = ?;

-- name: InsertGlobalSecret :execrows
-- Inserts the secret unless one of the name exists: of two first uses at
-- once, one wins and both read what it wrote.
INSERT INTO global_secrets (name, nonce, ciphertext, updated_at) VALUES (?, ?, ?, ?)
ON CONFLICT (name) DO NOTHING;

-- name: GetBuildServer :one
SELECT * FROM servers WHERE role = 'build' ORDER BY id LIMIT 1;

-- name: SetServerRole :exec
UPDATE servers SET role = ?, ssh_address = ?, ssh_user = ?, ssh_port = ?, ssh_host_key = ?, updated_at = ?
WHERE id = ?;

-- name: ClearServerHostKey :exec
UPDATE servers SET ssh_host_key = NULL, updated_at = ? WHERE id = ?;

-- name: ListNodesProjectIDs :many
SELECT id FROM projects WHERE deploy_mode = 'nodes' ORDER BY id;
