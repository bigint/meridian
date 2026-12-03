-- name: GetObservability :one
SELECT * FROM observability WHERE id = 1;

-- name: PutObservability :exec
INSERT INTO observability (id, event_days, metrics_days, updated_at) VALUES (1, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET event_days = excluded.event_days, metrics_days = excluded.metrics_days,
  updated_at = excluded.updated_at;

-- name: SetCollectHealth :exec
UPDATE servers SET collect_health = ?, collect_reported_at = ? WHERE id = ?;

-- name: SetClickHouseConn :exec
-- The connection is kept; retention stays as it is, or is the default.
INSERT INTO observability (id, clickhouse_url, clickhouse_user, clickhouse_database, connected_at, updated_at)
VALUES (1, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET clickhouse_url = excluded.clickhouse_url, clickhouse_user = excluded.clickhouse_user,
  clickhouse_database = excluded.clickhouse_database, connected_at = excluded.connected_at, updated_at = excluded.updated_at;

-- name: ClearClickHouseConn :exec
UPDATE observability SET clickhouse_url = NULL, clickhouse_user = NULL, clickhouse_database = NULL,
  connected_at = NULL, updated_at = ? WHERE id = 1;
