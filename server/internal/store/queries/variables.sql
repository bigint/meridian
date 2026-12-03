-- name: ListVariables :many
SELECT * FROM variables WHERE service_id = ? ORDER BY name;

-- name: DeleteVariables :exec
DELETE FROM variables WHERE service_id = ?;

-- name: InsertVariable :exec
INSERT INTO variables (service_id, name, nonce, ciphertext, updated_at) VALUES (?, ?, ?, ?, ?);

-- name: CountVariables :one
-- How many variables a service has: their names and values stay sealed.
SELECT COUNT(*) FROM variables WHERE service_id = ?;
