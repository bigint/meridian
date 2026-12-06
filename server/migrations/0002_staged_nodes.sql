-- The nodes a service is set to run on, staged with its other changes:
-- the deployment that applies them runs there, and they become its
-- service_nodes once it goes live. NULL is no change.
ALTER TABLE services ADD COLUMN draft_nodes UUID[]
  CHECK (draft_nodes IS NULL OR cardinality(draft_nodes) > 0);

-- The nodes a deployment runs on: the staged ones for the deployment that
-- applies them, else its service's service_nodes as they were when it
-- started deploying, so an earlier deployment keeps its own nodes while a
-- later one moves. NULL, or none of them live, is the service's
-- service_nodes.
ALTER TABLE deployments ADD COLUMN nodes UUID[];

UPDATE deployments d SET nodes = (
  SELECT array_agg(server_id ORDER BY server_id) FROM service_nodes
  WHERE service_id = d.service_id
)
WHERE status IN ('deploying', 'active');
