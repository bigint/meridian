-- Every change desired state reads leaves a row here, in its own transaction,
-- and wakes the control planes listening on "changes". A reader takes only
-- rows whose transaction (xid) is below every running one, so a transaction
-- that commits late can't leave a row behind one already taken.
CREATE TABLE changes (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  xid XID8 NOT NULL DEFAULT pg_current_xact_id(),
  topic TEXT NOT NULL,
  key UUID,
  at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX changes_xid ON changes (xid, id);
CREATE INDEX changes_at ON changes (at);

-- Arguments: the topic, then the column holding the key ('' for none).
CREATE FUNCTION note_change() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  key_column TEXT := NULLIF(TG_ARGV[1], '');
  old_key UUID;
  new_key UUID;
BEGIN
  IF TG_OP <> 'INSERT' THEN
    old_key := (to_jsonb(OLD) ->> key_column)::uuid;
    INSERT INTO changes (topic, key) VALUES (TG_ARGV[0], old_key);
  END IF;
  IF TG_OP <> 'DELETE' THEN
    new_key := (to_jsonb(NEW) ->> key_column)::uuid;
    IF TG_OP = 'INSERT' OR new_key IS DISTINCT FROM old_key THEN
      INSERT INTO changes (topic, key) VALUES (TG_ARGV[0], new_key);
    END IF;
  END IF;
  PERFORM pg_notify('changes', '');
  RETURN NULL;
END
$$;

-- Updates count only when a column other than the ignored ones moved, so
-- liveness checkpoints, build log posts and report heartbeats write none.
CREATE TRIGGER servers_added_or_removed AFTER INSERT OR DELETE ON servers
  FOR EACH ROW EXECUTE FUNCTION note_change('server', 'id');
CREATE TRIGGER servers_changed AFTER UPDATE ON servers
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{last_seen_at,node_seen_at,memory_free,collect_health,updated_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{last_seen_at,node_seen_at,memory_free,collect_health,updated_at}'::text[])
  ) EXECUTE FUNCTION note_change('server', 'id');

CREATE TRIGGER services_added_or_removed AFTER INSERT OR DELETE ON services
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'id');
CREATE TRIGGER services_changed AFTER UPDATE ON services
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{draft,draft_nodes,updated_at,last_head,variables_changed_at,auto_deploy_paused_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{draft,draft_nodes,updated_at,last_head,variables_changed_at,auto_deploy_paused_at}'::text[])
  ) EXECUTE FUNCTION note_change('service', 'id');

CREATE TRIGGER deployments_added_or_removed AFTER INSERT OR DELETE ON deployments
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER deployments_changed AFTER UPDATE ON deployments
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{heard_at,build_log_bytes,build_log_cut,image_pruned_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{heard_at,build_log_bytes,build_log_cut,image_pruned_at}'::text[])
  ) EXECUTE FUNCTION note_change('service', 'service_id');

CREATE TRIGGER service_nodes_added_or_removed AFTER INSERT OR DELETE ON service_nodes
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER service_nodes_changed AFTER UPDATE ON service_nodes
  FOR EACH ROW WHEN (OLD IS DISTINCT FROM NEW) EXECUTE FUNCTION note_change('service', 'service_id');

CREATE TRIGGER service_domains_added_or_removed AFTER INSERT OR DELETE ON service_domains
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER service_domains_changed AFTER UPDATE ON service_domains
  FOR EACH ROW WHEN (OLD IS DISTINCT FROM NEW) EXECUTE FUNCTION note_change('service', 'service_id');

CREATE TRIGGER registry_credentials_added_or_removed AFTER INSERT OR DELETE ON registry_credentials
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER registry_credentials_changed AFTER UPDATE ON registry_credentials
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - 'updated_at') IS DISTINCT FROM (to_jsonb(NEW) - 'updated_at')
  ) EXECUTE FUNCTION note_change('service', 'service_id');

CREATE TRIGGER deleted_services_added_or_removed AFTER INSERT OR DELETE ON deleted_services
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER deleted_services_changed AFTER UPDATE ON deleted_services
  FOR EACH ROW WHEN (OLD IS DISTINCT FROM NEW) EXECUTE FUNCTION note_change('service', 'service_id');

CREATE TRIGGER unit_reports_added_or_removed AFTER INSERT OR DELETE ON unit_reports
  FOR EACH ROW EXECUTE FUNCTION note_change('unit', 'server_id');
CREATE TRIGGER unit_reports_changed AFTER UPDATE ON unit_reports
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - 'reported_at') IS DISTINCT FROM (to_jsonb(NEW) - 'reported_at')
  ) EXECUTE FUNCTION note_change('unit', 'server_id');

CREATE TRIGGER tunnel_added_or_removed AFTER INSERT OR DELETE ON tunnel
  FOR EACH ROW EXECUTE FUNCTION note_change('tunnel', '');
CREATE TRIGGER tunnel_changed AFTER UPDATE ON tunnel
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{status,connections,error,checked_at,updated_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{status,connections,error,checked_at,updated_at}'::text[])
  ) EXECUTE FUNCTION note_change('tunnel', '');
