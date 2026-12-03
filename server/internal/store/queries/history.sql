-- name: ListServiceNames :many
SELECT id, name FROM services;

-- name: ListServerNames :many
-- Every server, deleted ones too: history outlives them.
SELECT id, name FROM servers;

-- name: ListLiveDeploymentsSince :many
-- Deployments that were live after since, for deploy markers: a scope id of
-- 0 doesn't filter. A deployment's finished_at is when it went live while it
-- is active, and when it was replaced once removed. The newest 2,000.
SELECT deployments.id, deployments.service_id, deployments.status, deployments.created_at, deployments.started_at,
  deployments.finished_at, services.name AS service_name
FROM deployments JOIN services ON services.id = deployments.service_id
WHERE deployments.status IN ('active', 'removed') AND deployments.finished_at >= sqlc.arg(since)
  AND (CAST(sqlc.arg(service_id) AS INTEGER) = 0 OR deployments.service_id = sqlc.arg(service_id))
  AND (CAST(sqlc.arg(project_id) AS INTEGER) = 0 OR services.project_id = sqlc.arg(project_id))
  AND (CAST(sqlc.arg(server_id) AS INTEGER) = 0 OR services.server_id = sqlc.arg(server_id))
  AND (CAST(sqlc.arg(deployment_id) AS INTEGER) = 0 OR deployments.id = sqlc.arg(deployment_id))
ORDER BY deployments.id DESC LIMIT 2000;
