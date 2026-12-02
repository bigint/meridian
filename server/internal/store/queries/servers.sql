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

-- name: GetServer :one
SELECT * FROM servers WHERE id = ?;

-- name: GetServerByMachineID :one
SELECT * FROM servers WHERE machine_id = ?;

-- name: GetUnclaimedServerByHostname :one
SELECT * FROM servers WHERE machine_id IS NULL AND hostname = ? ORDER BY id LIMIT 1;

-- name: GetUnclaimedServerByName :one
SELECT * FROM servers WHERE machine_id IS NULL AND name = ? ORDER BY id LIMIT 1;

-- name: ListUnclaimedServers :many
SELECT * FROM servers WHERE machine_id IS NULL ORDER BY id;

-- name: ListAssignedServersNamed :many
-- Servers Git places, known by this host as hostname or name, that some
-- other machine claimed: candidates for a rebuilt machine to take back.
SELECT * FROM servers
WHERE (hostname = sqlc.arg(host) OR name = sqlc.arg(host))
  AND machine_id IS NOT NULL AND machine_id != sqlc.arg(machine_id)
  AND EXISTS (SELECT 1 FROM assignments WHERE assignments.server_id = servers.id)
ORDER BY id;

-- name: ListServersWithMachineIDExcept :many
SELECT * FROM servers WHERE machine_id = ? AND id != ?;

-- name: ServerHasAssignments :one
SELECT EXISTS (SELECT 1 FROM assignments WHERE server_id = ?);

-- name: DeleteServer :exec
DELETE FROM servers WHERE id = ?;

-- name: CreateAgentServer :one
INSERT INTO servers (name, hostname, labels, created_at, updated_at)
VALUES (?, ?, '{}', ?, ?)
RETURNING *;

-- name: UpdateServerReport :exec
-- What a snapshot says about its server.
UPDATE servers SET machine_id = ?, labels = ?, agent_version = ?, interval_seconds = ?,
  latitude = ?, longitude = ?, last_seen_at = ?, updated_at = ?
WHERE id = ?;

-- name: TouchServerSeen :exec
UPDATE servers SET last_seen_at = ? WHERE id = ?;

-- name: CreateServer :one
INSERT INTO servers (name, hostname, created_at, updated_at)
VALUES (?, ?, ?, ?)
RETURNING id;

-- name: ListNodeServers :many
-- The servers hosts: ["*"] names in a nodes project.
SELECT * FROM servers WHERE role = 'node' ORDER BY id;
