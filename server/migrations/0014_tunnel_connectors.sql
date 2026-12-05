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

ALTER TABLE tunnel DROP COLUMN stale_connectors;
