-- Every server reports with the token it got when it joined; agents run by
-- hand with a token of their own are gone. Their tokens stop working: one
-- no server holds, and one whose server never joined (a joined server has
-- at least one role). Those servers' rows stay until they are removed.
UPDATE agent_tokens SET revoked_at = now(), updated_at = now()
WHERE revoked_at IS NULL
  AND (server_id IS NULL OR server_id IN (SELECT id FROM servers WHERE roles = '[]'));

ALTER TABLE agent_tokens DROP COLUMN fleet;
