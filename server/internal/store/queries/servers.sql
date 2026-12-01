-- name: GetServerByHostname :one
SELECT * FROM servers WHERE hostname = ? ORDER BY id LIMIT 1;

-- name: GetServerByName :one
SELECT * FROM servers WHERE name = ? ORDER BY id LIMIT 1;

-- name: ListUnassignedAgentServers :many
-- Servers an agent made (they have a machine ID) that no app is assigned to.
SELECT * FROM servers
WHERE machine_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM assignments WHERE assignments.server_id = servers.id)
ORDER BY id;

-- name: RenameServer :exec
UPDATE servers SET name = ?, hostname = ?, updated_at = ? WHERE id = ?;

-- name: CreateServer :one
INSERT INTO servers (name, hostname, created_at, updated_at)
VALUES (?, ?, ?, ?)
RETURNING id;
