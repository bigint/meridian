-- name: GetGlobalSecret :one
SELECT * FROM global_secrets WHERE name = ?;

-- name: InsertGlobalSecret :execrows
-- Inserts the secret unless one of the name exists: of two first uses at
-- once, one wins and both read what it wrote.
INSERT INTO global_secrets (name, nonce, ciphertext, updated_at) VALUES (?, ?, ?, ?)
ON CONFLICT (name) DO NOTHING;

-- name: GetBuildServer :one
SELECT * FROM servers WHERE role = 'build' ORDER BY id LIMIT 1;

-- name: SetServerRole :exec
UPDATE servers SET role = ?, ssh_address = ?, ssh_user = ?, ssh_port = ?, ssh_host_key = ?, updated_at = ?
WHERE id = ?;

-- name: ClearServerHostKey :exec
UPDATE servers SET ssh_host_key = NULL, updated_at = ? WHERE id = ?;

-- name: ListNodesProjectIDs :many
SELECT id FROM projects WHERE deploy_mode = 'nodes' ORDER BY id;

-- name: PinServerHostKey :execrows
-- Pins the host key the first connection saw, unless one is pinned already.
UPDATE servers SET ssh_host_key = ?, updated_at = ?
WHERE id = ? AND (ssh_host_key IS NULL OR ssh_host_key = '');

-- name: SetAppBuildProblem :exec
UPDATE apps SET build_problem = ? WHERE id = ?;

-- name: QueueBuild :execrows
-- Queues the project's build of image at commit_sha, unless there is one
-- already.
INSERT INTO builds (project_id, source_repo, commit_sha, image, tag, status, created_at)
VALUES (?, ?, ?, ?, ?, 'queued', ?)
ON CONFLICT (project_id, image, commit_sha) DO NOTHING;

-- name: SupersedeQueuedBuilds :exec
-- Cancels the project's queued builds of the image at other commits: the
-- newest commit wins.
UPDATE builds SET status = 'cancelled', error = ?, finished_at = ?
WHERE project_id = ? AND image = ? AND status = 'queued' AND commit_sha != ?;

-- name: RequeueBuilding :exec
-- Builds a stopped Meridian left building start again.
UPDATE builds SET status = 'queued', started_at = NULL WHERE status = 'building';

-- name: OldestQueuedBuild :one
SELECT * FROM builds WHERE status = 'queued' ORDER BY created_at, id LIMIT 1;

-- name: SetQueuedBuildsWaiting :exec
-- Says on every queued build why none can start.
UPDATE builds SET error = sqlc.narg(reason) WHERE status = 'queued' AND error IS NOT sqlc.narg(reason);

-- name: StartBuild :execrows
UPDATE builds SET status = 'building', started_at = ?, error = NULL, log = ''
WHERE id = ? AND status = 'queued';

-- name: SetBuildLog :exec
UPDATE builds SET log = ? WHERE id = ?;

-- name: FinishBuild :exec
UPDATE builds SET status = ?, error = ?, log = ?, finished_at = ? WHERE id = ?;

-- name: CancelQueuedBuild :execrows
UPDATE builds SET status = 'cancelled', finished_at = ? WHERE id = ? AND status = 'queued';

-- name: RequeueBuild :execrows
-- Queues a failed or cancelled build again, at its commit, as if new.
UPDATE builds SET status = 'queued', error = NULL, log = '', started_at = NULL, finished_at = NULL
WHERE id = ? AND status IN ('failed', 'cancelled');

-- name: NewerLiveBuild :one
-- The project's newest build of the image queued after id that is queued,
-- building or pushed: a rebuild of id would undo it.
SELECT id, tag, status FROM builds
WHERE project_id = ? AND image = ? AND id > ? AND status IN ('queued', 'building', 'pushed')
ORDER BY id DESC LIMIT 1;

-- name: GetBuild :one
SELECT * FROM builds WHERE id = ?;

-- name: ListBuildsForApp :many
-- An app's builds, newest first, without their logs: an image is the
-- app's only within its project.
SELECT id, source_repo, commit_sha, tag, status, error, created_at, started_at, finished_at FROM builds
WHERE project_id = ? AND image = ? ORDER BY created_at DESC, id DESC LIMIT ?;

-- name: SetAppSwitches :exec
-- Build on push and Deploy on push of one app row.
UPDATE apps SET build_on_push = ?, deploy_on_push = ? WHERE id = ?;

-- name: SetAppDeployOnPush :exec
-- Deploy on push, set by hand: never paused by a roll back.
UPDATE apps SET deploy_on_push = ?, deploy_paused_at = NULL WHERE id = ?;

-- name: PauseDeployOnPush :exec
-- A roll back turns Deploy on push off, and says when.
UPDATE apps SET deploy_on_push = 0, deploy_paused_at = ? WHERE id = ?;

-- name: SetConfigBuildOnPush :exec
-- Build on push of every destination of a config: they share a source.
UPDATE apps SET build_on_push = ? WHERE project_id = ? AND config_path = ?;

-- name: QueuedBuildsWaitWith :one
-- Whether some queued build waits for reason.
SELECT EXISTS (SELECT 1 FROM builds WHERE status = 'queued' AND error = sqlc.arg(reason)) AS waiting;
