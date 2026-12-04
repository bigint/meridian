-- ClickHouse comes from the environment the installer writes
-- (MERIDIAN_CLICKHOUSE_*) and is never kept here: Settings no longer
-- connects or changes it. What stays is how long history keeps data.
ALTER TABLE observability
  DROP COLUMN clickhouse_url,
  DROP COLUMN clickhouse_user,
  DROP COLUMN clickhouse_database,
  DROP COLUMN connected_at;
ALTER TABLE observability RENAME TO retention;

DELETE FROM global_secrets WHERE name = 'clickhouse_password';
ALTER TABLE global_secrets DROP CONSTRAINT global_secrets_name_check;
ALTER TABLE global_secrets
  ADD CONSTRAINT global_secrets_name_check CHECK (name IN ('github_token', 'cloudflare_api_token'));
