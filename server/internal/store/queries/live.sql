-- name: GetPlacementByContainer :one
SELECT id, kind, service_id FROM placements WHERE server_id = ? AND container_id = ?;

-- name: ListContainersOfServer :many
SELECT id, container_id FROM placements WHERE server_id = ?;

-- name: ListServiceIDsOnServer :many
SELECT DISTINCT service_id FROM placements WHERE placements.server_id = sqlc.arg(server_id) AND service_id IS NOT NULL
UNION
SELECT id FROM services WHERE services.server_id = sqlc.arg(server_id);

-- name: GetPlacementWithServer :one
SELECT placements.*, servers.name AS server_name FROM placements JOIN servers ON servers.id = placements.server_id
WHERE placements.id = ?;

-- name: ListPlacementsByIDs :many
SELECT id, server_id, container_id FROM placements WHERE id IN (sqlc.slice('ids'));

-- name: ListProxies :many
-- Torii on every server, the first 20 by server.
SELECT placements.*, servers.name AS server_name FROM placements JOIN servers ON servers.id = placements.server_id
WHERE placements.kind = 'proxy' ORDER BY placements.server_id, placements.id LIMIT 20;

-- name: ListProxiesOfService :many
-- Torii on each server the service runs or is placed on, the first 20.
SELECT placements.*, servers.name AS server_name FROM placements JOIN servers ON servers.id = placements.server_id
WHERE placements.kind = 'proxy' AND placements.server_id IN (
  SELECT p.server_id FROM placements p WHERE p.service_id = sqlc.arg(service_id)
  UNION SELECT s.server_id FROM services s WHERE s.id = sqlc.arg(service_id) AND s.server_id IS NOT NULL)
ORDER BY placements.server_id, placements.id LIMIT 20;

-- name: CountProxyServers :one
SELECT COUNT(DISTINCT server_id) FROM placements WHERE kind = 'proxy';

-- name: ListCurrentPlacementsOfService :many
-- The service's current containers, running ones first, the first 20.
SELECT placements.*, servers.name AS server_name FROM placements JOIN servers ON servers.id = placements.server_id
WHERE placements.service_id = sqlc.arg(service_id) AND (placements.state = 'running' OR NOT EXISTS (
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
