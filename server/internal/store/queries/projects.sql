-- name: GetProject :one
SELECT * FROM projects WHERE id = ?;

-- name: ListProjects :many
SELECT * FROM projects ORDER BY name, id;

-- name: CreateProject :one
INSERT INTO projects (name, created_at, updated_at) VALUES (?, ?, ?)
RETURNING *;

-- name: RenameProject :exec
UPDATE projects SET name = ?, updated_at = ? WHERE id = ?;

-- name: DeleteProject :exec
DELETE FROM projects WHERE id = ?;

-- name: ListProjectServiceCounts :many
SELECT project_id, count(*) AS services FROM services GROUP BY project_id;
