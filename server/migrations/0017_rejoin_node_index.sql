-- The node index a deleted server gave up. Its machine, joining again with
-- the WireGuard key it kept, gets that index back while no other node
-- holds it, so the units' network on the machine stays on its subnet.
ALTER TABLE servers
  ADD COLUMN former_node_index BIGINT CHECK (former_node_index BETWEEN 1 AND 254),
  ADD CHECK (deleted_at IS NOT NULL OR former_node_index IS NULL);

-- Nothing reads which server a join token joined. Expired tokens are
-- deleted as new ones are made, by expires_at.
DROP INDEX join_tokens_server_id;
ALTER TABLE join_tokens DROP COLUMN server_id;

-- No query filters or orders servers by last_seen_at, and events are
-- filtered by an ILIKE prefix of action, which a btree can't serve.
DROP INDEX servers_last_seen_at;
DROP INDEX events_action;
