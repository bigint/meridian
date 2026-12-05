-- The connectors (Cloudflare's client ids) that held the tunnel when its
-- token last changed. They run the old token, which can't connect again,
-- and keep serving until every node runs a connector with the new one; then
-- the reconciler hangs them up, the removed node's among them.
ALTER TABLE tunnel ADD COLUMN stale_connectors TEXT[] NOT NULL DEFAULT '{}';
