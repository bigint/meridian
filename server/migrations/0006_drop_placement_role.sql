-- A service runs one kind of container, so a placement has no role.
DROP INDEX placements_server_kind;
ALTER TABLE placements DROP COLUMN role;
CREATE INDEX placements_server_kind ON placements (server_id, kind, service);
