-- Each attached volume has its own id, so one attached again after it was
-- removed starts empty. Volumes made before ids were named after their
-- service, so they take its id and keep their data.
UPDATE services SET settings = jsonb_set(settings, '{volume_id}', to_jsonb(id::text))
  WHERE settings ->> 'volume_path' IS NOT NULL;
UPDATE services SET draft = jsonb_set(draft, '{volume_id}', to_jsonb(id::text))
  WHERE draft ->> 'volume_path' IS NOT NULL;
UPDATE deployments SET settings = jsonb_set(settings, '{volume_id}', to_jsonb(service_id::text))
  WHERE settings ->> 'volume_path' IS NOT NULL;

-- Volumes removed, or whose service was deleted: every node deletes them,
-- data and all, once nothing mounts them. Kept for 30 days, so a node that
-- was down at the time still hears of it.
CREATE TABLE dropped_volumes (
  volume_id UUID PRIMARY KEY,
  service_id UUID NOT NULL,
  dropped_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX dropped_volumes_service_id ON dropped_volumes (service_id);

INSERT INTO dropped_volumes (volume_id, service_id, dropped_at)
  SELECT service_id, service_id, deleted_at FROM deleted_services;

DROP TABLE deleted_services;

CREATE TRIGGER dropped_volumes_added_or_removed AFTER INSERT OR DELETE ON dropped_volumes
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER dropped_volumes_changed AFTER UPDATE ON dropped_volumes
  FOR EACH ROW WHEN (OLD IS DISTINCT FROM NEW) EXECUTE FUNCTION note_change('service', 'service_id');

-- What a unit's volume holds, measured by its node now and then.
ALTER TABLE unit_reports ADD COLUMN volume_bytes BIGINT, ADD COLUMN volume_measured_at TIMESTAMPTZ;
CREATE INDEX unit_reports_volume ON unit_reports (unit_key) WHERE volume_bytes IS NOT NULL;

-- A new measurement alone is no change to the world.
DROP TRIGGER unit_reports_changed ON unit_reports;
CREATE TRIGGER unit_reports_changed AFTER UPDATE ON unit_reports
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - 'reported_at' - 'volume_bytes' - 'volume_measured_at')
      IS DISTINCT FROM (to_jsonb(NEW) - 'reported_at' - 'volume_bytes' - 'volume_measured_at')
  ) EXECUTE FUNCTION note_change('unit', 'server_id');
