-- The column holding each server's proxy mesh address, named for what it
-- holds.
ALTER TABLE servers RENAME COLUMN torii_address TO proxy_address;
