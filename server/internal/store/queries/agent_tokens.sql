-- name: CreateAgentToken :one
INSERT INTO agent_tokens (label, digest, fleet, created_at, updated_at)
VALUES (?, ?, ?, ?, ?)
RETURNING *;

-- name: GetActiveAgentTokenByDigest :one
SELECT * FROM agent_tokens WHERE digest = ? AND revoked_at IS NULL;

-- name: GetAgentTokenByDigest :one
-- Revoked or not, so a revoked token can be told apart from an unknown one.
SELECT * FROM agent_tokens WHERE digest = ?;

-- name: GetAgentToken :one
SELECT * FROM agent_tokens WHERE id = ?;

-- name: IsAgentTokenActive :one
SELECT EXISTS (SELECT 1 FROM agent_tokens WHERE id = ? AND revoked_at IS NULL);

-- name: TouchAgentToken :exec
UPDATE agent_tokens SET last_used_at = ?, updated_at = ? WHERE id = ?;

-- name: BindAgentToken :exec
UPDATE agent_tokens SET server_id = ?, updated_at = ? WHERE id = ?;

-- name: RevokeAgentToken :execrows
UPDATE agent_tokens SET revoked_at = ?, updated_at = ? WHERE id = ? AND revoked_at IS NULL;

-- name: ListAgentTokens :many
-- Live tokens first, newest first; then revoked ones, most recently revoked first.
SELECT agent_tokens.*, servers.name AS server_name
FROM agent_tokens LEFT JOIN servers ON servers.id = agent_tokens.server_id
ORDER BY agent_tokens.revoked_at IS NOT NULL, agent_tokens.revoked_at DESC, agent_tokens.created_at DESC, agent_tokens.id DESC;

-- name: CountActiveTokensForServer :one
SELECT COUNT(*) FROM agent_tokens WHERE server_id = ? AND revoked_at IS NULL;

-- name: UnbindTokensFromServer :exec
UPDATE agent_tokens SET server_id = NULL, updated_at = ? WHERE server_id = ?;

-- name: DeleteAgentTokensByLabel :exec
DELETE FROM agent_tokens WHERE label = ?;

-- name: RevokeServerTokens :exec
UPDATE agent_tokens SET revoked_at = ?, updated_at = ? WHERE server_id = ? AND revoked_at IS NULL;
