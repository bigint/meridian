-- Servers share the operator's own WireGuard network instead of Meridian's mesh.
-- A mesh server keeps its WireGuard key in server_key until its installer runs again.
ALTER TABLE servers DROP CONSTRAINT servers_deleted_mesh;
DROP INDEX servers_live_wg_key;
ALTER TABLE servers RENAME COLUMN wg_key TO server_key;
ALTER TABLE servers
  DROP COLUMN mesh_index,
  DROP COLUMN endpoint,
  DROP COLUMN lan_address,
  DROP COLUMN public_ip,
  DROP COLUMN nat_ip,
  ADD COLUMN private_address TEXT;

CREATE UNIQUE INDEX servers_live_server_key ON servers (server_key)
  WHERE deleted_at IS NULL AND server_key IS NOT NULL;
CREATE UNIQUE INDEX servers_live_private_address ON servers (private_address)
  WHERE deleted_at IS NULL AND private_address IS NOT NULL;
