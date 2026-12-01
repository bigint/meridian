-- name: GetProject :one
SELECT * FROM projects WHERE id = ?;

-- name: ListProjects :many
SELECT * FROM projects ORDER BY name, id;

-- name: CreateProject :one
INSERT INTO projects (name, git_host, repo_full_name, default_branch, installation_id, config_globs, direct_commits, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: RecordParseFailure :execrows
-- One more failure when the parser failed on this head last time too.
UPDATE projects
SET parse_failures = CASE WHEN parse_failed_sha = sqlc.arg(head) THEN parse_failures + 1 ELSE 1 END,
    parse_failed_sha = sqlc.arg(head),
    synced_at = sqlc.arg(synced_at),
    updated_at = sqlc.arg(updated_at),
    config_errors = sqlc.arg(config_errors)
WHERE id = sqlc.arg(id);

-- name: RecordSync :exec
UPDATE projects
SET last_synced_sha = ?,
    synced_at = ?,
    updated_at = ?,
    config_errors = ?,
    parse_failed_sha = NULL,
    parse_failures = 0
WHERE id = ?;
