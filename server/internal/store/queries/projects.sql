-- name: GetProject :one
SELECT * FROM projects WHERE id = ?;

-- name: ListProjects :many
SELECT * FROM projects ORDER BY name, id;

-- name: CreateProject :one
INSERT INTO projects (name, git_host, repo_full_name, default_branch, installation_id, config_globs, direct_commits, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: RecordSync :exec
-- parse_failed_sha and parse_failures are no longer written anywhere else;
-- this only clears what an older Meridian left in them.
UPDATE projects
SET last_synced_sha = ?,
    synced_at = ?,
    updated_at = ?,
    config_errors = ?,
    parse_failed_sha = NULL,
    parse_failures = 0
WHERE id = ?;

-- name: RecordChecked :exec
-- Read from the Git host just now. Column writes: these run every 30 seconds
-- and never move updated_at.
UPDATE projects SET checked_at = ?, sync_error = NULL WHERE id = ?;

-- name: RecordSyncError :exec
UPDATE projects SET sync_error = ? WHERE id = ?;

-- name: GetProjectByRepo :one
-- The project that has this repository, ignoring case, other than except.
SELECT * FROM projects WHERE lower(repo_full_name) = lower(sqlc.arg(repo)) AND id != sqlc.arg(except) LIMIT 1;

-- name: UpdateProject :exec
UPDATE projects
SET name = ?, repo_full_name = ?, default_branch = ?, installation_id = ?, config_globs = ?, direct_commits = ?, updated_at = ?
WHERE id = ?;

-- name: DeleteProject :exec
DELETE FROM projects WHERE id = ?;

-- name: ListProjectAppCounts :many
-- Apps per project; accessories alone are not apps.
SELECT project_id, count(*) AS apps FROM apps WHERE kind != 'accessories' GROUP BY project_id;

-- name: SetProjectDeployMode :exec
UPDATE projects SET deploy_mode = ?, updated_at = ? WHERE id = ?;
