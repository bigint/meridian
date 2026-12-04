-- When the server's meridian-node last fetched its desired state, kept at
-- most every 15 seconds: a deployment waits only for the nodes whose
-- meridian-node is fetching, whatever their snapshots say. NULL until it
-- first does.
ALTER TABLE servers ADD COLUMN node_seen_at TIMESTAMPTZ;

-- Services deleted when they had a volume, or had had one: every node
-- deletes their volumes, data and all. Kept for 30 days, so a node that
-- was down at the time still hears of it.
CREATE TABLE deleted_services (
  service_id BIGINT PRIMARY KEY,
  deleted_at TIMESTAMPTZ NOT NULL
);
