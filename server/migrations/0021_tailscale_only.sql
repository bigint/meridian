-- Meridian runs no WireGuard of its own: servers reach each other at their
-- tailnet names, and each node advertises its container subnet to the
-- tailnet as a subnet route. A server no longer has a mesh address or a
-- WireGuard key; the Tailscale node it joined from is what it proves it is
-- the same machine with when it joins again. Dropping mesh_index drops the
-- check that a deleted row holds no indexes, so it comes back for the node
-- index alone.
ALTER TABLE servers DROP COLUMN mesh_index;
ALTER TABLE servers DROP COLUMN wg_public_key;
ALTER TABLE servers ADD COLUMN tailscale_id TEXT;
ALTER TABLE servers ADD COLUMN tailnet_ip TEXT;
ALTER TABLE servers ADD COLUMN subnet_routed BOOLEAN;
ALTER TABLE servers ADD CHECK (deleted_at IS NULL OR node_index IS NULL);
CREATE UNIQUE INDEX servers_live_tailscale_id ON servers (tailscale_id)
  WHERE deleted_at IS NULL AND tailscale_id IS NOT NULL;
