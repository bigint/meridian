-- name: ListServersOrdered :many
SELECT * FROM servers ORDER BY name, id;

-- name: ListRunningServicePlacements :many
SELECT service_id, server_id, role, version, health FROM placements
WHERE state = 'running' AND service_id IS NOT NULL;
