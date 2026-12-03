-- name: CreateInvite :one
INSERT INTO invites (digest, email, invited_by, expires_at, created_at) VALUES (?, ?, ?, ?, ?)
RETURNING *;

-- name: GetInviteByDigest :one
SELECT * FROM invites WHERE digest = ?;

-- name: AcceptInvite :execrows
UPDATE invites SET accepted_at = ? WHERE id = ? AND accepted_at IS NULL;

-- name: ListOpenInvites :many
SELECT * FROM invites WHERE accepted_at IS NULL AND expires_at > ? ORDER BY created_at DESC;

-- name: DeleteInvite :execrows
DELETE FROM invites WHERE id = ?;
