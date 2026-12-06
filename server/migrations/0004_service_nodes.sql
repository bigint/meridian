-- Each service names the nodes it runs on, not its project: one by
-- default, which Meridian picks on its first deploy, or more to run it in
-- several places. This replaces a project's nodes, a service's pin
-- (services.server_id) and the one_node setting.
CREATE TABLE service_nodes (
  service_id UUID NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  server_id UUID NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  PRIMARY KEY (service_id, server_id)
);

CREATE INDEX service_nodes_server_id ON service_nodes (server_id);

-- Each service keeps running where it runs now. One on one node (a volume,
-- or one_node) keeps the node it is pinned to; one on every node keeps
-- each live node its project may use. A service that never deployed has
-- none and is placed on its first deploy.
WITH current AS (
  SELECT s.id, s.project_id, s.server_id,
      COALESCE(d.settings ->> 'volume_path', '') <> ''
        OR COALESCE((d.settings ->> 'one_node')::boolean, false) AS on_one_node
    FROM services s JOIN LATERAL (
      SELECT x.settings FROM deployments x
      WHERE x.service_id = s.id AND x.status IN ('deploying', 'active')
      ORDER BY CASE x.status WHEN 'deploying' THEN 0 ELSE 1 END, x.id DESC LIMIT 1
    ) d ON true
),
live AS (
  SELECT id FROM servers WHERE deleted_at IS NULL AND node_index IS NOT NULL
)
INSERT INTO service_nodes (service_id, server_id)
SELECT c.id, c.server_id FROM current c JOIN live ON live.id = c.server_id
  WHERE c.on_one_node
UNION
SELECT c.id, live.id FROM current c CROSS JOIN live
  WHERE NOT c.on_one_node
    AND (NOT EXISTS (SELECT 1 FROM project_nodes pn WHERE pn.project_id = c.project_id)
      OR EXISTS (SELECT 1 FROM project_nodes pn
                 WHERE pn.project_id = c.project_id AND pn.server_id = live.id));

DROP TABLE project_nodes;
DROP INDEX services_server_id;
ALTER TABLE services DROP COLUMN server_id;

UPDATE services SET settings = settings - 'one_node', draft = draft - 'one_node';
UPDATE deployments SET settings = settings - 'one_node';
