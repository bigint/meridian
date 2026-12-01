-- name: ListReleaseCommitsByProject :many
SELECT releases.app_id, releases.commit_sha
FROM releases JOIN apps ON apps.id = releases.app_id
WHERE apps.project_id = ?;

-- name: CreateRelease :exec
INSERT INTO releases (app_id, version, commit_sha, author, committed_at, message, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: DeleteReleasesByApp :exec
DELETE FROM releases WHERE app_id = ?;
