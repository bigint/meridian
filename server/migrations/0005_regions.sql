-- Regions: every server is in one of the built-in regions (server/src/regions.rs),
-- and a service asks for a count of copies in each region instead of naming servers.
ALTER TABLE servers ADD COLUMN region TEXT;

CREATE TABLE service_regions (
  service_id UUID NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  region TEXT NOT NULL,
  count INTEGER NOT NULL CHECK (count > 0),
  PRIMARY KEY (service_id, region)
);

-- The regions a service is set to, staged until the next deploy; null when unchanged.
ALTER TABLE services ADD COLUMN draft_regions JSONB
  CHECK (draft_regions IS NULL OR jsonb_typeof(draft_regions) = 'array');
-- The regions a deployment was made with.
ALTER TABLE deployments ADD COLUMN regions JSONB
  CHECK (regions IS NULL OR jsonb_typeof(regions) = 'array');

-- A server's region is its region label when that is one of the codes, else the
-- nearest region to its place, else none.
WITH regions (code, latitude, longitude) AS (VALUES
  ('us-east', 39.04, -77.49),
  ('us-west', 37.34, -121.89),
  ('ca-central', 45.50, -73.57),
  ('sa-east', -23.55, -46.63),
  ('eu-west', 51.51, -0.13),
  ('eu-central', 50.11, 8.68),
  ('eu-north', 59.33, 18.07),
  ('me-central', 25.20, 55.27),
  ('af-south', -26.20, 28.05),
  ('asia-south', 12.97, 77.59),
  ('asia-southeast', 1.35, 103.82),
  ('asia-east', 35.68, 139.69),
  ('au-southeast', -33.87, 151.21)
)
UPDATE servers SET region = COALESCE(
  (SELECT code FROM regions WHERE code = lower(trim(servers.labels ->> 'region'))),
  (SELECT code FROM regions
     WHERE servers.latitude IS NOT NULL AND servers.longitude IS NOT NULL
     ORDER BY asin(sqrt(
       power(sin(radians(regions.latitude - servers.latitude) / 2), 2)
       + cos(radians(servers.latitude)) * cos(radians(regions.latitude))
         * power(sin(radians(regions.longitude - servers.longitude) / 2), 2)
     ))
     LIMIT 1)
);

INSERT INTO service_regions (service_id, region, count)
SELECT service_nodes.service_id, servers.region, count(*)
  FROM service_nodes JOIN servers ON servers.id = service_nodes.server_id
  WHERE servers.region IS NOT NULL AND servers.deleted_at IS NULL
  GROUP BY service_nodes.service_id, servers.region;

-- Staged regions take the place of staged nodes; a staged node change is dropped.
ALTER TABLE services DROP COLUMN draft_nodes;

DROP TRIGGER services_changed ON services;
CREATE TRIGGER services_changed AFTER UPDATE ON services
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{draft,draft_regions,updated_at,last_head,variables_changed_at,auto_deploy_paused_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{draft,draft_regions,updated_at,last_head,variables_changed_at,auto_deploy_paused_at}'::text[])
  ) EXECUTE FUNCTION note_change('service', 'id');
