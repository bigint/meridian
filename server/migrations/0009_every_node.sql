-- A service without a volume runs on every node its project may use; one
-- with a volume runs on one of them, the node services.server_id pins it to.

-- The nodes a project may use. A project with no rows may use every node.
CREATE TABLE project_nodes (
  project_id BIGINT NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  server_id BIGINT NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  PRIMARY KEY (project_id, server_id)
);

CREATE INDEX project_nodes_server_id ON project_nodes (server_id);

-- The address of the container serving a unit, on its node's container
-- subnet; NULL while none does, or when the node named another address.
ALTER TABLE unit_reports ADD COLUMN address TEXT;

-- Only a service with a volume is pinned to a node.
UPDATE services SET server_id = NULL WHERE COALESCE(settings ->> 'volume_path', '') = '';
