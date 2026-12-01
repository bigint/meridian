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
