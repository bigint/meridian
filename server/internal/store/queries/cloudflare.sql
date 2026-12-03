-- name: GetCloudflare :one
SELECT * FROM cloudflare WHERE id = 1;

-- name: PutCloudflare :exec
INSERT INTO cloudflare (id, account_id, zone_id, zone_name, updated_at) VALUES (1, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET account_id = excluded.account_id, zone_id = excluded.zone_id,
  zone_name = excluded.zone_name, updated_at = excluded.updated_at;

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

-- name: ListServiceDomains :many
-- Every service, with its domain and the node it is placed on.
SELECT services.id, services.name, projects.name AS project_name, services.domain, services.server_id
FROM services JOIN projects ON projects.id = services.project_id
ORDER BY services.id;

-- name: SetServiceDomain :exec
UPDATE services SET domain = ?, updated_at = ? WHERE id = ?;

-- name: DomainTaken :one
-- Whether another service has domain, as the one Meridian made or one of
-- its own.
SELECT EXISTS (
  SELECT 1 FROM services WHERE services.domain = sqlc.arg(domain) AND services.id != sqlc.arg(id)
  UNION ALL SELECT 1 FROM service_domains WHERE service_domains.name = sqlc.arg(name)
);

-- name: ListCustomDomains :many
-- Every service's own domains.
SELECT service_domains.service_id, service_domains.name
FROM service_domains ORDER BY service_domains.name;

-- name: ListDomainsOfService :many
SELECT name FROM service_domains WHERE service_id = ? ORDER BY name;

-- name: AddServiceDomain :exec
INSERT INTO service_domains (service_id, name, created_at) VALUES (?, ?, ?);

-- name: DeleteServiceDomain :execrows
DELETE FROM service_domains WHERE service_id = ? AND name = ?;

-- name: ClearDomainsIn :exec
-- Forgets every domain in a zone: sqlc.arg(suffix) is "%.<zone>".
UPDATE services SET domain = NULL, updated_at = ? WHERE domain LIKE sqlc.arg(suffix);

-- name: DeleteAllDNSRecords :exec
DELETE FROM dns_records;
