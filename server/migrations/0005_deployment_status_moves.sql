-- A deployment's status moves only forward, so a bug can't bring a finished
-- deployment back or skip a step:
--
--   queued     → building, failed, cancelled
--   building   → queued (its builder went away), deploying, failed, cancelled
--   deploying  → active, failed, cancelled
--   active     → removed
--
-- failed, cancelled and removed are final. Any other move fails the
-- statement with check_violation, and its transaction rolls back.
CREATE FUNCTION deployment_status_moves() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status = OLD.status OR (OLD.status, NEW.status) IN (
    ('queued', 'building'), ('queued', 'failed'), ('queued', 'cancelled'),
    ('building', 'queued'), ('building', 'deploying'), ('building', 'failed'), ('building', 'cancelled'),
    ('deploying', 'active'), ('deploying', 'failed'), ('deploying', 'cancelled'),
    ('active', 'removed')
  ) THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'deployment % can''t go from % to %', OLD.id, OLD.status, NEW.status
    USING ERRCODE = 'check_violation';
END;
$$;

CREATE TRIGGER deployment_status_moves
  BEFORE UPDATE OF status ON deployments
  FOR EACH ROW EXECUTE FUNCTION deployment_status_moves();
