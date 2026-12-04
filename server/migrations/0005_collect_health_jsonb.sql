-- An agent's collect report is a JSON object, so it is kept as one rather
-- than as text checked to parse.
ALTER TABLE servers DROP CONSTRAINT servers_collect_health_check;
ALTER TABLE servers
  ALTER COLUMN collect_health TYPE JSONB USING collect_health::jsonb,
  ADD CONSTRAINT servers_collect_health_check
    CHECK (collect_health IS NULL OR jsonb_typeof(collect_health) = 'object');
