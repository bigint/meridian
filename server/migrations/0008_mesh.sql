-- Meridian's own WireGuard mesh. Every server has an
-- address on meridian0, the mesh_index'th host of 10.0.0.0/22, which no
-- node's subnet takes, and a key it made itself, which also proves a
-- rejoining server is the same machine.
--
-- * endpoint: host:port other servers dial it at, when it has a public
--   address or a forwarded port; NULL behind NAT, where it dials out.
-- * lan_address: its address on its own network, as it last reported.
-- * public_ip: the address its reports came from, as Meridian saw it: two
--   servers seen from one address sit behind one NAT, and dial each other
--   on their LAN addresses.
-- * nat_ip: the public address its WireGuard handshakes arrive from, as a
--   server with an endpoint sees them: what public_ip can't say when it
--   reaches Meridian over a private network or a VPN.
--
-- A deleted server gives up its mesh address with its node index.
ALTER TABLE servers
  ADD COLUMN mesh_index BIGINT UNIQUE CHECK (mesh_index BETWEEN 1 AND 1022),
  ADD COLUMN wg_key TEXT,
  ADD COLUMN endpoint TEXT,
  ADD COLUMN lan_address TEXT,
  ADD COLUMN public_ip TEXT,
  ADD COLUMN nat_ip TEXT,
  ADD CONSTRAINT servers_deleted_mesh CHECK (deleted_at IS NULL OR mesh_index IS NULL);

CREATE UNIQUE INDEX servers_live_wg_key ON servers (wg_key)
  WHERE deleted_at IS NULL AND wg_key IS NOT NULL;

DROP INDEX servers_live_tailscale_id;
ALTER TABLE servers
  DROP COLUMN tailnet_name,
  DROP COLUMN tailscale_id,
  DROP COLUMN tailnet_ip;
