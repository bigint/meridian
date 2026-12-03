-- Every node runs a connector of one Cloudflare Tunnel, and each node's
-- Torii sends a request for a service that runs elsewhere on over the mesh,
-- to that node's Torii. A domain's record points at the tunnel once and
-- never moves.

-- The tunnel, while Cloudflare is connected. The row comes first, with its
-- name, so a tunnel made at Cloudflare just before a crash is found by that
-- name and not made twice. tunnel_id is NULL until Cloudflare made it; the
-- token is sealed with the AAD "for/tunnel/1/token". status is what
-- Cloudflare last said: inactive, healthy, degraded or down.
DROP TABLE tunnels;
CREATE TABLE tunnel (
  id integer PRIMARY KEY CHECK (id = 1),
  account_id text NOT NULL,
  name text NOT NULL,
  tunnel_id text,
  token_nonce blob,
  token_ciphertext blob,
  status text,
  connections integer NOT NULL DEFAULT 0,
  error text,
  checked_at datetime,
  created_at datetime NOT NULL,
  updated_at datetime NOT NULL
);

-- Where other nodes reach this node's Torii, at its mesh listener: the
-- address its Kaji last reported, on the node's container subnet.
ALTER TABLE servers ADD COLUMN torii_address text;

-- Domains a service is served on besides the one Meridian made for it, such
-- as a client's own. Each is a record in whichever zone the token can see
-- it in.
CREATE TABLE service_domains (
  id integer PRIMARY KEY AUTOINCREMENT,
  service_id integer NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  name text NOT NULL UNIQUE,
  created_at datetime NOT NULL
);
CREATE INDEX service_domains_service_id ON service_domains (service_id);
