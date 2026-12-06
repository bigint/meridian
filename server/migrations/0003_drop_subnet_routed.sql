-- Nothing reports whether the tailnet routes a node's subnet any more: the
-- installer waits for the route, and says how to approve it, as it joins.
ALTER TABLE servers DROP COLUMN subnet_routed;
