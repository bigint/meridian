-- Every service has a memory and a CPU limit: one with none takes 1 GiB and
-- 1 core, and one outside 256 MiB to 8 GiB or a quarter of a core to 8 moves
-- to the nearest end. A deployment keeps the settings it was made with, so
-- what runs changes on a service's next deploy.
CREATE FUNCTION pg_temp.limited(settings JSONB) RETURNS JSONB
LANGUAGE sql IMMUTABLE AS $$
  SELECT settings || jsonb_build_object(
    'memory_mib', CASE m WHEN 0 THEN 1024 ELSE LEAST(GREATEST(m, 256), 8192) END,
    'cpu_millicores', CASE c WHEN 0 THEN 1000 ELSE LEAST(GREATEST(c, 250), 8000) END
  )
  FROM (SELECT (settings ->> 'memory_mib')::BIGINT AS m,
               (settings ->> 'cpu_millicores')::BIGINT AS c) AS old
$$;

UPDATE services SET settings = pg_temp.limited(settings), draft = pg_temp.limited(draft);

-- A draft equal to the settings is no draft.
UPDATE services SET draft = NULL WHERE draft = settings;

DROP FUNCTION pg_temp.limited(JSONB);
