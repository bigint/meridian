-- Cloudflare serves the services: each node runs a tunnel connector, and each
-- service's domain is a record in one zone pointing at its node's tunnel.

-- One row, while Cloudflare is connected: the zone services' domains are
-- made in. The API token is the global secret "cloudflare_api_token".
CREATE TABLE cloudflare (
  id integer PRIMARY KEY CHECK (id = 1),
  account_id text NOT NULL,
  zone_id text NOT NULL,
  zone_name text NOT NULL,
  updated_at datetime NOT NULL
);

-- A node's tunnel. The row comes first, with its name, so a tunnel made at
-- Cloudflare just before a crash is found by that name and not made twice.
-- tunnel_id is NULL until Cloudflare made it; the token is sealed with the
-- AAD "for/tunnel/<id>/token". status is what Cloudflare last said:
-- inactive, healthy, degraded or down.
CREATE TABLE tunnels (
  id integer PRIMARY KEY AUTOINCREMENT,
  server_id integer NOT NULL UNIQUE REFERENCES servers (id),
  account_id text NOT NULL,
  name text NOT NULL UNIQUE,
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

-- The DNS records Meridian made: a service's domain, a CNAME to its node's
-- tunnel. A record whose service is gone, moved or renamed is deleted.
CREATE TABLE dns_records (
  id integer PRIMARY KEY AUTOINCREMENT,
  zone_id text NOT NULL,
  name text NOT NULL,
  record_id text NOT NULL,
  content text NOT NULL,
  service_id integer REFERENCES services (id) ON DELETE SET NULL,
  updated_at datetime NOT NULL,
  UNIQUE (zone_id, name)
);
CREATE INDEX dns_records_service_id ON dns_records (service_id);
