-- name: GetPlacementByContainer :one
SELECT id, kind, app_id FROM placements WHERE server_id = ? AND container_id = ?;

-- name: ListContainersOfServer :many
SELECT id, container_id FROM placements WHERE server_id = ?;

-- name: ListAppIDsOnServer :many
SELECT DISTINCT app_id FROM placements WHERE placements.server_id = sqlc.arg(server_id) AND app_id IS NOT NULL
UNION
SELECT DISTINCT app_id FROM assignments WHERE assignments.server_id = sqlc.arg(server_id);

-- name: GetPlacementWithServer :one
SELECT placements.*, servers.name AS server_name FROM placements JOIN servers ON servers.id = placements.server_id
WHERE placements.id = ?;

-- name: ListPlacementsByIDs :many
SELECT id, server_id, container_id FROM placements WHERE id IN (sqlc.slice('ids'));

-- name: ListProxies :many
-- kamal-proxy on every server, the first 20 by server.
SELECT placements.*, servers.name AS server_name FROM placements JOIN servers ON servers.id = placements.server_id
WHERE placements.kind = 'proxy' ORDER BY placements.server_id, placements.id LIMIT 20;

-- name: ListProxiesOfApp :many
-- kamal-proxy on each server the app is placed on or assigned to, the first 20.
SELECT placements.*, servers.name AS server_name FROM placements JOIN servers ON servers.id = placements.server_id
WHERE placements.kind = 'proxy' AND placements.server_id IN (
  SELECT p.server_id FROM placements p WHERE p.app_id = sqlc.arg(app_id)
  UNION SELECT a.server_id FROM assignments a WHERE a.app_id = sqlc.arg(app_id))
ORDER BY placements.server_id, placements.id LIMIT 20;

-- name: CountProxyServers :one
SELECT COUNT(DISTINCT server_id) FROM placements WHERE kind = 'proxy';

-- name: ListCurrentPlacementsOfApp :many
-- The app's current containers, running ones first, the first 20.
SELECT placements.*, servers.name AS server_name FROM placements JOIN servers ON servers.id = placements.server_id
WHERE placements.app_id = sqlc.arg(app_id) AND (placements.state = 'running' OR NOT EXISTS (
  SELECT 1 FROM placements newer
  WHERE newer.server_id = placements.server_id AND newer.kind = placements.kind
    AND newer.service IS placements.service AND newer.role IS placements.role
    AND newer.destination = placements.destination AND newer.id != placements.id
    AND (newer.state = 'running'
      OR COALESCE(newer.started_at, '') > COALESCE(placements.started_at, '')
      OR (COALESCE(newer.started_at, '') = COALESCE(placements.started_at, '') AND newer.id > placements.id))))
ORDER BY CASE WHEN placements.state = 'running' THEN 0 ELSE 1 END, placements.id LIMIT 20;

-- name: ListAppContainersOnServers :many
SELECT container_id, name, version FROM placements WHERE kind = 'app' AND server_id IN (sqlc.slice('servers'));
