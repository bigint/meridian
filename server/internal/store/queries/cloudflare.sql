-- name: GetCloudflare :one
SELECT * FROM cloudflare WHERE id = 1;

-- name: PutCloudflare :exec
INSERT INTO cloudflare (id, account_id, updated_at) VALUES (1, ?, ?)
ON CONFLICT (id) DO UPDATE SET account_id = excluded.account_id, updated_at = excluded.updated_at;

-- name: DeleteCloudflare :exec
DELETE FROM cloudflare;

-- name: GetTunnel :one
SELECT * FROM tunnel WHERE id = 1;

-- name: CreateTunnel :one
INSERT INTO tunnel (id, account_id, name, created_at, updated_at) VALUES (1, ?, ?, ?, ?)
RETURNING *;

-- name: SetTunnelMade :exec
UPDATE tunnel SET tunnel_id = ?, token_nonce = ?, token_ciphertext = ?, error = NULL, updated_at = ?
WHERE id = 1;

-- name: SetTunnelStatus :exec
UPDATE tunnel SET status = ?, connections = ?, error = ?, checked_at = ? WHERE id = 1;

-- name: DeleteTunnel :exec
DELETE FROM tunnel;

-- name: ListDNSRecords :many
SELECT dns_records.*, services.name AS service_name, projects.name AS project_name
FROM dns_records
LEFT JOIN services ON services.id = dns_records.service_id
LEFT JOIN projects ON projects.id = services.project_id
ORDER BY dns_records.name;

-- name: PutDNSRecord :exec
INSERT INTO dns_records (zone_id, name, record_id, content, service_id, updated_at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (zone_id, name) DO UPDATE SET record_id = excluded.record_id, content = excluded.content,
  service_id = excluded.service_id, updated_at = excluded.updated_at;

-- name: DeleteDNSRecord :exec
DELETE FROM dns_records WHERE id = ?;

-- name: DomainTaken :one
-- Whether a service is served on name already.
SELECT EXISTS (SELECT 1 FROM service_domains WHERE name = ?);

-- name: ListCustomDomains :many
-- Every service's domains, each service's in the order they were added.
SELECT service_domains.service_id, service_domains.name
FROM service_domains ORDER BY service_domains.service_id, service_domains.id;

-- name: ListDomainsOfService :many
-- A service's domains in the order they were added: the first is its
-- public one.
SELECT name FROM service_domains WHERE service_id = ? ORDER BY id;

-- name: AddServiceDomain :exec
INSERT INTO service_domains (service_id, name, created_at) VALUES (?, ?, ?);

-- name: DeleteServiceDomain :execrows
DELETE FROM service_domains WHERE service_id = ? AND name = ?;

-- name: DeleteAllDNSRecords :exec
DELETE FROM dns_records;

-- name: ListDomainsWithOwners :many
-- Every service's domains with the service and project they serve, by name.
SELECT service_domains.name, services.id AS service_id, services.name AS service_name,
  projects.id AS project_id, projects.name AS project_name
FROM service_domains
JOIN services ON services.id = service_domains.service_id
JOIN projects ON projects.id = services.project_id
ORDER BY service_domains.name;
