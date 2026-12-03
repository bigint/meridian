-- name: GetDeployment :one
SELECT * FROM deployments WHERE id = ?;

-- name: CreateDeployment :one
INSERT INTO deployments (service_id, actor_id, kind, commit_sha, commit_message, image, settings,
  variables_nonce, variables_ciphertext, status, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: ListDeploymentsOfService :many
SELECT deployments.id, service_id, actor_id, kind, commit_sha, commit_message, image, status, error, server_id,
  deployments.created_at, started_at, finished_at, users.name AS actor_name, users.email_address AS actor_email
FROM deployments LEFT JOIN users ON users.id = deployments.actor_id
WHERE service_id = ? ORDER BY deployments.id DESC LIMIT ?;

-- name: CancelQueuedDeployments :many
-- Queued deployments of the service, other than the one just made, are cancelled.
UPDATE deployments SET status = 'cancelled', finished_at = sqlc.arg(now)
WHERE service_id = sqlc.arg(service_id) AND status = 'queued' AND id != sqlc.arg(keep)
RETURNING id;

-- name: CancelPendingDeployments :many
-- Queued and building deployments of the service are cancelled: a builder
-- hears it at its next log write.
UPDATE deployments SET status = 'cancelled', finished_at = sqlc.arg(now)
WHERE service_id = sqlc.arg(service_id) AND status IN ('queued', 'building')
RETURNING id;

-- name: SetDeploymentStatus :exec
UPDATE deployments SET status = ?, error = ?, finished_at = ? WHERE id = ?;

-- name: StartDeploymentBuild :exec
UPDATE deployments SET status = 'building', started_at = ?, server_id = ? WHERE id = ? AND status = 'queued';

-- name: OldestQueuedDeployment :one
SELECT * FROM deployments WHERE status = 'queued' ORDER BY created_at, id LIMIT 1;

-- name: FinishBuild :exec
UPDATE deployments SET status = 'deploying', image = ? WHERE id = ? AND status = 'building';

-- name: ReplaceBuild :exec
-- A build that finished after a newer deployment went out is removed, with
-- its image kept to roll back to.
UPDATE deployments SET status = 'removed', image = ?, build_log = ?, build_log_cut = ?, finished_at = ? WHERE id = ? AND status = 'building';

-- name: CountNewerLive :one
-- Deployments of the service newer than id that are deploying or active.
SELECT COUNT(*) FROM deployments WHERE service_id = sqlc.arg(service_id) AND id > sqlc.arg(id) AND status IN ('deploying', 'active');

-- name: CountNewerActive :one
SELECT COUNT(*) FROM deployments WHERE service_id = sqlc.arg(service_id) AND id > sqlc.arg(id) AND status = 'active';

-- name: AppendBuildLog :exec
UPDATE deployments SET build_log = ?, build_log_cut = ?, heard_at = ? WHERE id = ?;

-- name: HearBuild :exec
-- The builder's heartbeat: an empty log write.
UPDATE deployments SET heard_at = ? WHERE id = ?;

-- name: FailQuietBuilds :many
-- Builds whose builder hasn't posted since before: it went away.
UPDATE deployments SET status = 'failed', error = sqlc.arg(error), build_log = build_log || sqlc.arg(line), finished_at = sqlc.arg(now)
WHERE status = 'building' AND (heard_at < sqlc.arg(before) OR (heard_at IS NULL AND started_at < sqlc.arg(before)))
RETURNING id;

-- name: FailServerBuilds :many
-- Builds a deleted builder had claimed.
UPDATE deployments SET status = 'failed', error = sqlc.arg(error), build_log = build_log || sqlc.arg(line), finished_at = sqlc.arg(now)
WHERE status = 'building' AND server_id = sqlc.arg(server_id)
RETURNING id;

-- name: ActiveDeployment :one
SELECT * FROM deployments WHERE service_id = ? AND status = 'active' ORDER BY id DESC LIMIT 1;

-- name: CurrentDeployment :one
-- The deployment a node should run: the newest deploying one, else the active one.
SELECT * FROM deployments WHERE service_id = ? AND status IN ('deploying', 'active')
ORDER BY CASE status WHEN 'deploying' THEN 0 ELSE 1 END, id DESC LIMIT 1;

-- name: RemoveOtherActive :exec
UPDATE deployments SET status = 'removed', finished_at = sqlc.arg(now)
WHERE service_id = sqlc.arg(service_id) AND status IN ('active', 'deploying') AND id < sqlc.arg(keep);

-- name: ActivateDeployment :exec
UPDATE deployments SET status = 'active', finished_at = ? WHERE id = ? AND status = 'deploying';

-- name: StaleBuilds :many
-- Builds a builder claimed and never wrote a line for: it went away.
SELECT id FROM deployments WHERE status = 'building' AND started_at < ? AND build_log = '';

-- name: RemoveOlderDeploying :exec
-- A newer image replaces older ones not yet running.
UPDATE deployments SET status = 'removed', finished_at = sqlc.arg(now)
WHERE service_id = sqlc.arg(service_id) AND status = 'deploying' AND id < sqlc.arg(keep);

-- name: RequeueDeployment :exec
UPDATE deployments SET status = 'queued', started_at = NULL, server_id = NULL, build_log = '', build_log_cut = 0, heard_at = NULL WHERE id = ?;

-- name: ListActiveDeployments :many
-- The active deployment of every service: the board compares it with what runs.
SELECT d.service_id, d.id, d.image FROM deployments d
WHERE d.status = 'active' AND d.id = (SELECT MAX(x.id) FROM deployments x WHERE x.service_id = d.service_id AND x.status = 'active');

-- name: ListBusyServices :many
-- Services with a deployment on its way: queued, building or deploying.
SELECT DISTINCT service_id FROM deployments WHERE status IN ('queued', 'building', 'deploying');

-- name: NewestDeployment :one
SELECT * FROM deployments WHERE service_id = ? ORDER BY id DESC LIMIT 1;

-- name: ListNewestDeployments :many
-- The newest deployment of every service: a project's page shows its status.
SELECT d.service_id, d.id, d.status FROM deployments d
WHERE d.id = (SELECT MAX(x.id) FROM deployments x WHERE x.service_id = d.service_id);

-- name: ListRecentDeployments :many
-- The newest deployments fleet-wide with one of the statuses, with their
-- service and project.
SELECT deployments.id, deployments.service_id, deployments.actor_id, deployments.kind, deployments.commit_sha,
  deployments.commit_message, deployments.image, deployments.status, deployments.error, deployments.created_at,
  deployments.started_at, deployments.finished_at, services.name AS service_name, projects.id AS project_id,
  projects.name AS project_name, users.name AS actor_name, users.email_address AS actor_email
FROM deployments JOIN services ON services.id = deployments.service_id JOIN projects ON projects.id = services.project_id
LEFT JOIN users ON users.id = deployments.actor_id
WHERE deployments.status IN (sqlc.slice('statuses'))
ORDER BY deployments.id DESC LIMIT ?;

-- name: ListLastDeployOfProjects :many
-- The newest deployment of every project that has one, with its service.
SELECT deployments.id, deployments.service_id, deployments.status, deployments.created_at,
  services.name AS service_name, services.project_id
FROM deployments JOIN services ON services.id = deployments.service_id
WHERE deployments.id IN (
  SELECT MAX(x.id) FROM deployments x JOIN services sx ON sx.id = x.service_id GROUP BY sx.project_id);
