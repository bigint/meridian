-- name: ListServersOrdered :many
SELECT * FROM servers ORDER BY name, id;

-- name: ListDeployableAppsWithProject :many
SELECT apps.id, apps.project_id, apps.service, apps.destination, apps.kind, apps.config_path,
  apps.version_path, apps.source_repo, apps.hostnames, projects.name AS project_name, projects.repo_full_name
FROM apps JOIN projects ON projects.id = apps.project_id
WHERE apps.kind != 'accessories'
ORDER BY apps.service, apps.destination, apps.id;

-- name: ListAllAssignments :many
SELECT app_id, server_id, role FROM assignments;

-- name: ListRunningAppPlacements :many
SELECT app_id, server_id, role, version, health FROM placements
WHERE state = 'running' AND app_id IS NOT NULL;

-- name: ListLatestReleases :many
-- The newest release of every app: by commit time, then id.
SELECT app_id, version, commit_sha FROM releases
WHERE releases.id = (SELECT r.id FROM releases r WHERE r.app_id = releases.app_id ORDER BY r.committed_at DESC, r.id DESC LIMIT 1);

-- name: ListProjectsForBoard :many
SELECT id, name, checked_at, created_at FROM projects ORDER BY name, id;

-- name: CountActiveDeploysByApp :many
-- Deploys still running: claimed by a CI run and not completed, or made in
-- the last 15 minutes and not yet claimed.
SELECT app_id, COUNT(*) AS n FROM deploys
WHERE (status != 'completed' AND ci_run_id IS NOT NULL)
   OR (ci_run_id IS NULL AND created_at >= sqlc.arg(unclaimed_since))
GROUP BY app_id;
