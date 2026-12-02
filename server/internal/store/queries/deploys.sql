-- name: DeleteDeploysByApp :exec
DELETE FROM deploys WHERE app_id = ?;

-- name: ListAppsAtCommit :many
-- The project's apps with a release or a deploy at the commit.
SELECT * FROM apps
WHERE project_id = ?1
  AND (id IN (SELECT releases.app_id FROM releases WHERE releases.commit_sha = ?2)
    OR id IN (SELECT deploys.app_id FROM deploys WHERE deploys.commit_sha = ?2))
ORDER BY id;

-- name: GetDeployByCommit :one
SELECT * FROM deploys WHERE app_id = ? AND commit_sha = ?;

-- name: CreateDeploy :one
INSERT INTO deploys (app_id, release_id, actor_id, kind, version, commit_sha, status, conclusion, ci_run_id, ci_url, ci_updated_at, started_at, finished_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: UpdateDeployRun :exec
UPDATE deploys
SET release_id = ?, version = ?, status = ?, conclusion = ?, ci_run_id = ?, ci_url = ?, ci_updated_at = ?, started_at = ?, finished_at = ?, updated_at = ?
WHERE id = ?;

-- name: GetReleaseAtCommit :one
-- The app's newest release at the commit.
SELECT * FROM releases WHERE app_id = ? AND commit_sha = ?
ORDER BY committed_at DESC, id DESC LIMIT 1;

-- name: GetLatestRelease :one
SELECT * FROM releases WHERE app_id = ?
ORDER BY committed_at DESC, id DESC LIMIT 1;

-- name: SetDeployVersion :exec
UPDATE deploys SET version = ?, updated_at = ? WHERE id = ?;

-- name: GetRelease :one
SELECT * FROM releases WHERE id = ?;

-- name: ListDeploysByApp :many
SELECT deploys.*, users.name AS actor_name, users.email_address AS actor_email
FROM deploys LEFT JOIN users ON users.id = deploys.actor_id
WHERE deploys.app_id = ? ORDER BY deploys.created_at DESC, deploys.id DESC LIMIT ?;

-- name: ListAppServers :many
-- The servers Git places the app on, by name.
SELECT DISTINCT servers.* FROM servers JOIN assignments ON assignments.server_id = servers.id
WHERE assignments.app_id = ? ORDER BY servers.name, servers.id;

-- name: ListRunningVersionsOfApp :many
SELECT server_id, version FROM placements WHERE app_id = ? AND state = 'running';

-- name: GetNewestUnfinishedDeploy :one
SELECT * FROM deploys WHERE app_id = ? AND status != 'completed'
ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: RestartDeploy :exec
-- A nodes redeploy at a commit that already has a deploy: the deploy starts
-- over, made now, so only reports from now on decide it.
UPDATE deploys
SET kind = ?, actor_id = ?, version = ?, status = 'pending', conclusion = NULL, started_at = NULL, finished_at = NULL,
    created_at = ?, updated_at = ?
WHERE id = ?;

-- name: ClaimDeploy :exec
-- A deploy sync made from a commit, claimed by the Meridian action that
-- made the commit.
UPDATE deploys SET kind = ?, actor_id = ?, updated_at = ? WHERE id = ?;
