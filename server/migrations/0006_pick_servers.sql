-- A service picks the servers it runs on again, instead of a count of copies in each region.
-- It keeps the servers it runs on (service_nodes), so nothing moves; staged regions are dropped.
ALTER TABLE services ADD COLUMN draft_nodes UUID[]
  CHECK (draft_nodes IS NULL OR cardinality(draft_nodes) > 0);

DROP TRIGGER services_changed ON services;
CREATE TRIGGER services_changed AFTER UPDATE ON services
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{draft,draft_nodes,updated_at,last_head,variables_changed_at,auto_deploy_paused_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{draft,draft_nodes,updated_at,last_head,variables_changed_at,auto_deploy_paused_at}'::text[])
  ) EXECUTE FUNCTION note_change('service', 'id');

ALTER TABLE services DROP COLUMN draft_regions;
ALTER TABLE deployments DROP COLUMN regions;
DROP TABLE service_regions;
