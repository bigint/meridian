-- Every server is on the tailnet, and the others reach its WireGuard at its
-- MagicDNS name on one port: no public address, and no port of its own
-- behind a NAT router. A name comes from the server itself, in its join or
-- its next report.
ALTER TABLE servers DROP COLUMN public_ip;
ALTER TABLE servers DROP COLUMN mesh_port;
ALTER TABLE servers ADD COLUMN tailnet_name TEXT;
