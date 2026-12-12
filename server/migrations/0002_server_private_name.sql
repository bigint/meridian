-- private_name: the name the installer looked private_address up by, such as
-- a Tailscale MagicDNS name; NULL when it was given the address.
ALTER TABLE servers ADD COLUMN private_name TEXT;
