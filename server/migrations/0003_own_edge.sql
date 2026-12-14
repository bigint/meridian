-- Meridian is its own edge: it answers DNS for one edge address, takes HTTPS on
-- its edges, and issues each domain's certificate from Let's Encrypt.

-- The edge address every domain points at, such as edge.example.com.
CREATE TABLE edge (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  address TEXT CHECK (address = lower(address) AND address <> ''),
  updated_at TIMESTAMPTZ NOT NULL
);

-- An edge's address on the internet, which can differ from the host's own
-- behind 1:1 NAT, and whether it answers DNS for the edge address.
ALTER TABLE servers
  ADD COLUMN public_ipv4 INET CHECK (family(public_ipv4) = 4 AND masklen(public_ipv4) = 32),
  ADD COLUMN public_ipv6 INET CHECK (family(public_ipv6) = 6 AND masklen(public_ipv6) = 128),
  ADD COLUMN nameserver BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN nameserver_since TIMESTAMPTZ,
  -- Holds units but runs none, as the node last said: out of the DNS answers.
  ADD COLUMN held BOOLEAN NOT NULL DEFAULT FALSE,
  ADD CHECK (NOT nameserver OR (edge AND public_ipv4 IS NOT NULL AND nameserver_since IS NOT NULL));

-- One certificate per service domain. The key is sealed for its name.
CREATE TABLE certificates (
  name TEXT PRIMARY KEY REFERENCES service_domains (name) ON DELETE CASCADE,
  state TEXT NOT NULL CHECK (state IN ('waiting_for_dns', 'issuing', 'issued', 'failed')),
  chain_pem TEXT,
  key BYTEA,
  serial TEXT,
  not_after TIMESTAMPTZ,
  attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  first_failed_at TIMESTAMPTZ,
  next_try_at TIMESTAMPTZ NOT NULL,
  retry_after TIMESTAMPTZ,
  last_error TEXT,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  CHECK ((chain_pem IS NULL) = (key IS NULL)),
  CHECK (state <> 'issued' OR chain_pem IS NOT NULL)
);

CREATE INDEX certificates_next_try_at ON certificates (next_try_at);

INSERT INTO certificates (name, state, next_try_at, created_at, updated_at)
SELECT name, 'waiting_for_dns', now(), now(), now() FROM service_domains;

-- Every domain gets a certificate to wait for; removing the domain removes it.
CREATE FUNCTION certificate_for_domain() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO certificates (name, state, next_try_at, created_at, updated_at)
  VALUES (NEW.name, 'waiting_for_dns', now(), now(), now())
  ON CONFLICT (name) DO NOTHING;
  RETURN NULL;
END;
$$;

CREATE TRIGGER service_domain_certificate AFTER INSERT ON service_domains
  FOR EACH ROW EXECUTE FUNCTION certificate_for_domain();

-- Open HTTP-01 challenges, so any replica answers Let's Encrypt.
CREATE TABLE acme_challenges (
  token TEXT PRIMARY KEY,
  name TEXT NOT NULL REFERENCES certificates (name) ON DELETE CASCADE,
  key_authorization TEXT NOT NULL,
  expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX acme_challenges_name ON acme_challenges (name);

-- What each edge last found probing another edge's public address.
CREATE TABLE edge_probes (
  prober UUID NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  target UUID NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  failures INTEGER NOT NULL CHECK (failures >= 0),
  ok_at TIMESTAMPTZ,
  reported_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (prober, target)
);

CREATE INDEX edge_probes_target ON edge_probes (target);

ALTER TABLE global_secrets DROP CONSTRAINT global_secrets_name_check;
ALTER TABLE global_secrets ADD CONSTRAINT global_secrets_name_check
  CHECK (name IN ('cloudflare_api_token', 'github_app_key', 'github_webhook_secret', 'acme_account_key'));

-- What nodes are told to serve reads these: the edge address and nameservers,
-- each edge's reachability (only when it crosses 3 failures), and issued
-- certificates.
CREATE TRIGGER edge_added_or_removed AFTER INSERT OR DELETE ON edge
  FOR EACH ROW EXECUTE FUNCTION note_change('edge', '');
CREATE TRIGGER edge_changed AFTER UPDATE ON edge
  FOR EACH ROW WHEN ((to_jsonb(OLD) - 'updated_at') IS DISTINCT FROM (to_jsonb(NEW) - 'updated_at'))
  EXECUTE FUNCTION note_change('edge', '');

CREATE TRIGGER edge_probes_added_or_removed AFTER INSERT OR DELETE ON edge_probes
  FOR EACH ROW EXECUTE FUNCTION note_change('edge', '');
CREATE TRIGGER edge_probes_changed AFTER UPDATE ON edge_probes
  FOR EACH ROW WHEN ((OLD.failures >= 3) IS DISTINCT FROM (NEW.failures >= 3))
  EXECUTE FUNCTION note_change('edge', '');

CREATE TRIGGER certificates_added_or_removed AFTER INSERT OR DELETE ON certificates
  FOR EACH ROW EXECUTE FUNCTION note_change('edge', '');
CREATE TRIGGER certificates_changed AFTER UPDATE ON certificates
  FOR EACH ROW WHEN (OLD.serial IS DISTINCT FROM NEW.serial OR OLD.state IS DISTINCT FROM NEW.state)
  EXECUTE FUNCTION note_change('edge', '');
