-- The ClickHouse Meridian keeps history in, and how long it keeps what nodes
-- report: events (logs, build logs, requests) and metrics. The login's
-- password is the sealed global secret clickhouse_password. No URL (NULL) means
-- not connected. No row means not connected and the default retention. Raw
-- host and container metrics are kept 7 days whatever this says, or less.
CREATE TABLE observability (
  id integer PRIMARY KEY CHECK (id = 1),
  event_days integer NOT NULL DEFAULT 14,
  metrics_days integer NOT NULL DEFAULT 90,
  clickhouse_url text,
  clickhouse_user text,
  clickhouse_database text,
  connected_at datetime,
  updated_at datetime
);

-- What a node's collector said of itself in its last report: JSON, as the
-- agent wrote it.
ALTER TABLE servers ADD COLUMN collect_health text;
ALTER TABLE servers ADD COLUMN collect_reported_at datetime;
