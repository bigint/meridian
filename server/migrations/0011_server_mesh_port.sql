-- The UDP port each server's WireGuard listens on, which the others reach
-- at its public address: several servers behind one NAT router each need
-- their own, forwarded to them.
ALTER TABLE servers ADD COLUMN mesh_port INTEGER NOT NULL DEFAULT 51820
  CHECK (mesh_port BETWEEN 1 AND 65535);
