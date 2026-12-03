-- name: GetServerByHostname :one
SELECT * FROM servers WHERE hostname = ? ORDER BY id LIMIT 1;

-- name: GetServerByName :one
SELECT * FROM servers WHERE name = ? ORDER BY id LIMIT 1;

-- name: ListUnassignedAgentServers :many
-- Servers an agent made (they have a machine ID) that no service is placed on.
SELECT * FROM servers
WHERE machine_id IS NOT NULL AND deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM services WHERE services.server_id = servers.id)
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
-- Servers with services placed on them, known by this host as hostname or
-- name, that some other machine claimed: candidates for a rebuilt machine to
-- take back.
SELECT * FROM servers
WHERE (hostname = sqlc.arg(host) OR name = sqlc.arg(host))
  AND machine_id IS NOT NULL AND machine_id != sqlc.arg(machine_id)
  AND EXISTS (SELECT 1 FROM services WHERE services.server_id = servers.id)
ORDER BY id;

-- name: ListServersWithMachineIDExcept :many
SELECT * FROM servers WHERE machine_id = ? AND id != ?;

-- name: ServerHasAssignments :one
SELECT EXISTS (SELECT 1 FROM services WHERE server_id = ?);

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

-- name: SetServerMemoryFree :exec
UPDATE servers SET memory_free = ? WHERE id = ?;

-- name: TouchServerSeen :exec
UPDATE servers SET last_seen_at = ? WHERE id = ?;

-- name: CreateServer :one
INSERT INTO servers (name, hostname, created_at, updated_at)
VALUES (?, ?, ?, ?)
RETURNING id;

-- name: ListLiveServers :many
-- Servers that haven't been deleted, oldest first.
SELECT * FROM servers WHERE deleted_at IS NULL ORDER BY id;

-- name: ListLiveNodes :many
SELECT * FROM servers WHERE deleted_at IS NULL AND node_index IS NOT NULL ORDER BY id;

-- name: UsedMeshIndexes :many
SELECT mesh_index FROM servers WHERE deleted_at IS NULL AND mesh_index IS NOT NULL ORDER BY mesh_index;

-- name: UsedNodeIndexes :many
SELECT node_index FROM servers WHERE deleted_at IS NULL AND node_index IS NOT NULL ORDER BY node_index;

-- name: CreateJoinedServer :one
INSERT INTO servers (name, hostname, machine_id, roles, public_ip, mesh_index, node_index, wg_public_key, labels, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, '{}', ?, ?)
RETURNING *;

-- name: UpdateJoinedServer :exec
-- A server that joins again (same machine) keeps its row and indexes.
UPDATE servers SET name = ?, hostname = ?, roles = ?, public_ip = ?, wg_public_key = ?, deleted_at = NULL,
  mesh_index = ?, node_index = ?, updated_at = ?
WHERE id = ?;

-- name: SoftDeleteServer :exec
-- A deleted server gives up its mesh and node indexes, so a new one can reuse them.
UPDATE servers SET deleted_at = ?, mesh_index = NULL, node_index = NULL, updated_at = ? WHERE id = ?;

-- name: SetServerTorii :exec
UPDATE servers SET torii_address = ? WHERE id = ?;

-- name: ListServedUnits :many
-- Each unit a live server reports serving, with where its Torii is.
SELECT unit_reports.unit_key, unit_reports.server_id, servers.torii_address
FROM unit_reports JOIN servers ON servers.id = unit_reports.server_id
WHERE unit_reports.status = 'succeeded' AND servers.deleted_at IS NULL AND servers.torii_address IS NOT NULL
ORDER BY unit_reports.server_id;
