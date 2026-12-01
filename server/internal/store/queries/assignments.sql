-- name: ListAssignmentsByApp :many
SELECT * FROM assignments WHERE app_id = ? ORDER BY id;

-- name: CreateAssignment :exec
INSERT INTO assignments (app_id, server_id, role, created_at, updated_at)
VALUES (?, ?, ?, ?, ?);

-- name: DeleteAssignment :exec
DELETE FROM assignments WHERE id = ?;

-- name: DeleteAssignmentsByApp :exec
DELETE FROM assignments WHERE app_id = ?;
