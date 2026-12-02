-- name: UpsertUnitReport :exec
INSERT INTO unit_reports (server_id, project_id, unit_key, version, fingerprint, status, error, reported_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (server_id, unit_key) DO UPDATE SET project_id = excluded.project_id, version = excluded.version,
  fingerprint = excluded.fingerprint, status = excluded.status, error = excluded.error, reported_at = excluded.reported_at;

-- name: DeleteUnitReport :exec
DELETE FROM unit_reports WHERE server_id = ? AND unit_key = ?;

-- name: ListUnitReportsForServer :many
SELECT * FROM unit_reports WHERE server_id = ? ORDER BY unit_key;

-- name: ListUnitReportsForApp :many
SELECT * FROM unit_reports WHERE project_id = ? AND unit_key = ? ORDER BY server_id;
