-- Domains are served through a Cloudflare Tunnel again, and Meridian is no
-- longer its own edge: no DNS answers, public addresses or certificates.

-- Where domains' records pointed while it was, so the records still pointing
-- there are taken over rather than refused as someone else's.
CREATE TABLE former_edge (
  id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
  address TEXT NOT NULL CHECK (address <> '')
);

INSERT INTO former_edge (address) SELECT address FROM edge WHERE address IS NOT NULL;

DROP TRIGGER service_domain_certificate ON service_domains;
DROP FUNCTION certificate_for_domain();
DROP TABLE acme_challenges;
DROP TABLE certificates;
DROP TABLE edge_probes;
DROP TABLE edge;

-- The checks on these columns go with them.
ALTER TABLE servers
  DROP COLUMN public_ipv4,
  DROP COLUMN public_ipv6,
  DROP COLUMN nameserver,
  DROP COLUMN nameserver_since,
  DROP COLUMN held;

DELETE FROM global_secrets WHERE name = 'acme_account_key';
ALTER TABLE global_secrets DROP CONSTRAINT global_secrets_name_check;
ALTER TABLE global_secrets ADD CONSTRAINT global_secrets_name_check
  CHECK (name IN ('cloudflare_api_token', 'github_app_key', 'github_webhook_secret'));

-- The Cloudflare account the API token works in.
CREATE TABLE cloudflare (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  account_id TEXT NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

-- The fleet's one Cloudflare Tunnel. Every edge runs a connector of it. Its
-- status is Cloudflare's word, kept as given.
CREATE TABLE tunnel (
  id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
  account_id TEXT NOT NULL,
  name TEXT NOT NULL,
  tunnel_id TEXT,
  token BYTEA CHECK (token IS NULL OR octet_length(token) >= 28),
  status TEXT,
  connections BIGINT NOT NULL DEFAULT 0 CHECK (connections >= 0),
  error TEXT,
  checked_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  CHECK (token IS NULL OR tunnel_id IS NOT NULL)
);

-- The tunnel connectors each node last reported running: Cloudflare's
-- client id for each (the connector id its cloudflared run made) and the
-- SHA-256 of the token it runs. The reconciler tells whose each of a
-- tunnel's connectors is, and whether it runs the tunnel's token now, by
-- these.
CREATE TABLE tunnel_connectors (
  client_id TEXT PRIMARY KEY,
  server_id UUID NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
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
  server_id UUID PRIMARY KEY REFERENCES servers (id) ON DELETE CASCADE,
  reported_at TIMESTAMPTZ NOT NULL
);

-- The DNS records Meridian made, so it changes and removes only its own.
CREATE TABLE dns_records (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  zone_id TEXT NOT NULL,
  name TEXT NOT NULL,
  record_id TEXT NOT NULL,
  content TEXT NOT NULL,
  service_id UUID REFERENCES services (id) ON DELETE SET NULL,
  UNIQUE (zone_id, name)
);

CREATE INDEX dns_records_service_id ON dns_records (service_id);

CREATE TRIGGER tunnel_added_or_removed AFTER INSERT OR DELETE ON tunnel
  FOR EACH ROW EXECUTE FUNCTION note_change('tunnel', '');
CREATE TRIGGER tunnel_changed AFTER UPDATE ON tunnel
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{status,connections,error,checked_at,updated_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{status,connections,error,checked_at,updated_at}'::text[])
  ) EXECUTE FUNCTION note_change('tunnel', '');

-- What the last Cloudflare pass found, for every replica's settings page:
-- only the leader runs the pass.
CREATE TABLE cloudflare_status (
  id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
  status JSONB NOT NULL
);
