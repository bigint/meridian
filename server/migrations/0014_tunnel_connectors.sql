-- The tunnel connectors each node last reported running: Cloudflare's
-- client id for each (the connector id its cloudflared run made) and the
-- SHA-256 of the token it runs. The reconciler tells whose each of the
-- tunnel's connectors is, and whether it runs the tunnel's token now, by
-- these, where it went by the address it connected from and when, so the
-- connectors listed when the token last changed are no longer kept.
CREATE TABLE tunnel_connectors (
  client_id TEXT PRIMARY KEY,
  server_id BIGINT NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL
);

CREATE INDEX tunnel_connectors_server_id ON tunnel_connectors (server_id);

-- When Meridian last took each node's connectors, on its own clock. A node
-- looks at its connectors just before each report, and reports them at
-- least every minute between deploys, so the reconciler hangs up a
-- connector no node reports only once every live node has reported since
-- it found it: a node's new connector waits for that node, however busy or
-- cut off it is.
CREATE TABLE tunnel_reports (
  server_id BIGINT PRIMARY KEY REFERENCES servers (id) ON DELETE CASCADE,
  reported_at TIMESTAMPTZ NOT NULL
);

ALTER TABLE tunnel DROP COLUMN stale_connectors;
