-- Only edges take public traffic: they run their region's tunnel connector
-- and get the public routes. Every node is one until it's turned off.
ALTER TABLE servers ADD COLUMN edge BOOLEAN NOT NULL DEFAULT TRUE;

-- A tunnel per region, a region being a server's region label, or global
-- for every server without one. The one tunnel there was goes to the
-- region of the first live node, so the records that point at it keep
-- working until the pass moves them.
ALTER TABLE tunnel ADD COLUMN region TEXT;
UPDATE tunnel SET region = COALESCE(
  (SELECT NULLIF(btrim(labels ->> 'region'), '')
     FROM servers WHERE deleted_at IS NULL AND node_index IS NOT NULL
     ORDER BY id LIMIT 1),
  'global');
ALTER TABLE tunnel ALTER COLUMN region SET NOT NULL;
ALTER TABLE tunnel DROP COLUMN id;
ALTER TABLE tunnel ADD PRIMARY KEY (region);
ALTER TABLE tunnel RENAME TO tunnels;
