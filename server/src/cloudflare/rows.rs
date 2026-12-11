use std::collections::BTreeSet;

use meridian_proto::node::Connector;
use sqlx::types::Json;
use sqlx::{PgConnection, PgExecutor};
use time::OffsetDateTime;
use uuid::Uuid;

use super::Status;

#[derive(Clone, Debug, sqlx::FromRow)]
pub struct TunnelRow {
    pub region: String,
    pub account_id: String,
    /// Chosen before Cloudflare makes it, so a crashed pass finds it by name.
    pub name: String,
    pub tunnel_id: Option<String>,
    pub status: Option<String>,
    pub connections: i64,
    pub error: Option<String>,
    pub checked_at: Option<OffsetDateTime>,
    pub updated_at: OffsetDateTime,
    /// Sealed.
    pub token: Option<Vec<u8>>,
}

#[derive(Clone, Debug, sqlx::FromRow)]
pub struct ReportedConnector {
    pub server_id: Uuid,
    pub live: bool,
    pub token_hash: String,
}

#[derive(Clone, Debug, sqlx::FromRow)]
pub struct DnsRow {
    pub id: Uuid,
    pub zone_id: String,
    pub name: String,
    pub record_id: String,
    pub content: String,
    pub service_id: Option<Uuid>,
}

#[derive(Clone, Debug, sqlx::FromRow)]
pub struct DomainRow {
    pub service_id: Uuid,
    pub name: String,
}

#[derive(Clone, Debug, sqlx::FromRow)]
pub struct OwnedDomain {
    pub name: String,
    pub service_id: Uuid,
    pub service_name: String,
    pub project_id: Uuid,
    pub project_name: String,
}

pub async fn account(db: impl PgExecutor<'_>) -> Result<Option<String>, sqlx::Error> {
    sqlx::query_scalar::<_, String>("SELECT account_id FROM cloudflare WHERE id = 1")
        .fetch_optional(db)
        .await
}

pub async fn put_account(
    db: impl PgExecutor<'_>,
    account_id: &str,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "INSERT INTO cloudflare (id, account_id, updated_at) VALUES (1, $1, $2)
         ON CONFLICT (id) DO UPDATE SET account_id = excluded.account_id, updated_at = excluded.updated_at",
    )
    .bind(account_id)
    .bind(now)
    .execute(db)
    .await
    .map(drop)
}

pub async fn delete_account(db: impl PgExecutor<'_>) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM cloudflare")
        .execute(db)
        .await
        .map(drop)
}

/// In region order.
pub async fn tunnels(db: impl PgExecutor<'_>) -> Result<Vec<TunnelRow>, sqlx::Error> {
    sqlx::query_as::<_, TunnelRow>(
        "SELECT region, account_id, name, tunnel_id, status, connections, error, checked_at,
                updated_at, token
         FROM tunnels ORDER BY region",
    )
    .fetch_all(db)
    .await
}

pub async fn create_tunnel(
    db: impl PgExecutor<'_>,
    region: &str,
    account_id: &str,
    name: &str,
    now: OffsetDateTime,
) -> Result<TunnelRow, sqlx::Error> {
    sqlx::query_as::<_, TunnelRow>(
        "INSERT INTO tunnels (region, account_id, name, created_at, updated_at)
         VALUES ($1, $2, $3, $4, $4)
         RETURNING region, account_id, name, tunnel_id, status, connections, error, checked_at,
           updated_at, token",
    )
    .bind(region)
    .bind(account_id)
    .bind(name)
    .bind(now)
    .fetch_one(db)
    .await
}

/// Only this moves `updated_at`, so that is when the token was last set.
pub async fn set_tunnel_made(
    db: impl PgExecutor<'_>,
    region: &str,
    tunnel_id: Option<&str>,
    token: Option<&[u8]>,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "UPDATE tunnels SET tunnel_id = $2, token = $3, error = NULL, updated_at = $4
         WHERE region = $1",
    )
    .bind(region)
    .bind(tunnel_id)
    .bind(token)
    .bind(now)
    .execute(db)
    .await
    .map(drop)
}

/// A removed node had a token and could serve its tunnel's traffic, so the token must change.
pub async fn rotation_due(db: impl PgExecutor<'_>, region: &str) -> Result<bool, sqlx::Error> {
    sqlx::query_scalar::<_, bool>(
        "SELECT EXISTS (
           SELECT 1 FROM servers, tunnels
           WHERE tunnels.region = $1 AND tunnels.token IS NOT NULL
             AND servers.roles @> '[\"node\"]'
             AND (servers.deleted_at > tunnels.updated_at
                  OR EXISTS (SELECT 1 FROM agent_tokens
                             WHERE agent_tokens.server_id = servers.id
                               AND agent_tokens.revoked_at > tunnels.updated_at))
         )",
    )
    .bind(region)
    .fetch_one(db)
    .await
}

pub async fn connectors(
    db: impl PgExecutor<'_>,
) -> Result<Vec<(String, ReportedConnector)>, sqlx::Error> {
    let rows = sqlx::query_as::<_, (String, Uuid, bool, String)>(
        "SELECT tunnel_connectors.client_id, tunnel_connectors.server_id,
                servers.deleted_at IS NULL AND servers.node_index IS NOT NULL,
                tunnel_connectors.token_hash
         FROM tunnel_connectors JOIN servers ON servers.id = tunnel_connectors.server_id",
    )
    .fetch_all(db)
    .await?;
    Ok(rows
        .into_iter()
        .map(|(client_id, server_id, live, token_hash)| {
            let connector = ReportedConnector {
                server_id,
                live,
                token_hash,
            };
            (client_id, connector)
        })
        .collect())
}

pub async fn connector_reports(
    db: impl PgExecutor<'_>,
) -> Result<Vec<(String, Option<OffsetDateTime>)>, sqlx::Error> {
    sqlx::query_as::<_, (String, Option<OffsetDateTime>)>(
        "SELECT servers.name, tunnel_reports.reported_at
         FROM servers LEFT JOIN tunnel_reports ON tunnel_reports.server_id = servers.id
         WHERE servers.deleted_at IS NULL AND servers.node_index IS NOT NULL
         ORDER BY servers.name, servers.id",
    )
    .fetch_all(db)
    .await
}

/// The server's stored connectors are exactly these, so a report of them changes no row.
pub async fn same_connectors(
    db: impl PgExecutor<'_>,
    server_id: Uuid,
    connectors: &[Connector],
) -> Result<bool, sqlx::Error> {
    let stored: BTreeSet<(String, String)> = sqlx::query_as::<_, (String, String)>(
        "SELECT client_id, token_hash FROM tunnel_connectors WHERE server_id = $1",
    )
    .bind(server_id)
    .fetch_all(db)
    .await?
    .into_iter()
    .collect();
    let reported: BTreeSet<(String, String)> = connectors
        .iter()
        .map(|c| (c.id.clone(), c.token_hash.clone()))
        .collect();
    Ok(stored == reported)
}

/// A connector another node reported becomes the reporting node's.
pub async fn put_connectors(
    conn: &mut PgConnection,
    server_id: Uuid,
    connectors: &[Connector],
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "INSERT INTO tunnel_reports (server_id, reported_at) VALUES ($1, $2)
         ON CONFLICT (server_id) DO UPDATE SET reported_at = excluded.reported_at",
    )
    .bind(server_id)
    .bind(now)
    .execute(&mut *conn)
    .await?;
    sqlx::query("DELETE FROM tunnel_connectors WHERE server_id = $1")
        .bind(server_id)
        .execute(&mut *conn)
        .await?;
    if connectors.is_empty() {
        return Ok(());
    }
    let ids: Vec<&str> = connectors.iter().map(|c| c.id.as_str()).collect();
    let hashes: Vec<&str> = connectors.iter().map(|c| c.token_hash.as_str()).collect();
    sqlx::query(
        "INSERT INTO tunnel_connectors (client_id, server_id, token_hash)
         SELECT client_id, $2::UUID, token_hash FROM UNNEST($1::TEXT[], $3::TEXT[]) AS r (client_id, token_hash)
         ON CONFLICT (client_id) DO UPDATE SET server_id = excluded.server_id,
           token_hash = excluded.token_hash",
    )
    .bind(&ids)
    .bind(server_id)
    .bind(&hashes)
    .execute(conn)
    .await
    .map(drop)
}

pub async fn set_tunnel_status(
    db: impl PgExecutor<'_>,
    region: &str,
    status: Option<&str>,
    connections: i64,
    error: Option<&str>,
    checked_at: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "UPDATE tunnels SET status = $2, connections = $3, error = $4, checked_at = $5
         WHERE region = $1",
    )
    .bind(region)
    .bind(status)
    .bind(connections)
    .bind(error)
    .bind(checked_at)
    .execute(db)
    .await
    .map(drop)
}

pub async fn delete_tunnel(db: impl PgExecutor<'_>, region: &str) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM tunnels WHERE region = $1")
        .bind(region)
        .execute(db)
        .await
        .map(drop)
}

pub async fn delete_tunnels(db: impl PgExecutor<'_>) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM tunnels")
        .execute(db)
        .await
        .map(drop)
}

pub async fn dns_records(db: impl PgExecutor<'_>) -> Result<Vec<DnsRow>, sqlx::Error> {
    sqlx::query_as::<_, DnsRow>(
        "SELECT id, zone_id, name, record_id, content, service_id FROM dns_records ORDER BY name",
    )
    .fetch_all(db)
    .await
}

pub struct NewRecord<'a> {
    pub zone_id: &'a str,
    pub name: &'a str,
    pub record_id: &'a str,
    pub content: &'a str,
    pub service_id: Uuid,
}

/// A service deleted since the pass read it is kept as none, so the next pass deletes the record.
pub async fn put_dns_record(
    db: impl PgExecutor<'_>,
    record: NewRecord<'_>,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "INSERT INTO dns_records (zone_id, name, record_id, content, service_id, updated_at)
         VALUES ($1, $2, $3, $4, (SELECT id FROM services WHERE id = $5), $6)
         ON CONFLICT (zone_id, name) DO UPDATE SET record_id = excluded.record_id,
           content = excluded.content, service_id = excluded.service_id,
           updated_at = excluded.updated_at",
    )
    .bind(record.zone_id)
    .bind(record.name)
    .bind(record.record_id)
    .bind(record.content)
    .bind(record.service_id)
    .bind(now)
    .execute(db)
    .await
    .map(drop)
}

/// When a record was last made or moved, if any is kept.
pub async fn last_record_change(
    db: impl PgExecutor<'_>,
) -> Result<Option<OffsetDateTime>, sqlx::Error> {
    sqlx::query_scalar("SELECT MAX(updated_at) FROM dns_records")
        .fetch_one(db)
        .await
}

pub async fn delete_dns_record(db: impl PgExecutor<'_>, id: Uuid) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM dns_records WHERE id = $1")
        .bind(id)
        .execute(db)
        .await
        .map(drop)
}

pub async fn delete_dns_records(db: impl PgExecutor<'_>) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM dns_records")
        .execute(db)
        .await
        .map(drop)
}

pub async fn domains(db: impl PgExecutor<'_>) -> Result<Vec<DomainRow>, sqlx::Error> {
    sqlx::query_as::<_, DomainRow>(
        "SELECT service_id, name FROM service_domains ORDER BY service_id, id",
    )
    .fetch_all(db)
    .await
}

pub async fn owned_domains(db: impl PgExecutor<'_>) -> Result<Vec<OwnedDomain>, sqlx::Error> {
    sqlx::query_as::<_, OwnedDomain>(
        "SELECT service_domains.name, services.id AS service_id, services.name AS service_name,
                projects.id AS project_id, projects.name AS project_name
         FROM service_domains
         JOIN services ON services.id = service_domains.service_id
         JOIN projects ON projects.id = services.project_id
         ORDER BY service_domains.name",
    )
    .fetch_all(db)
    .await
}

/// What the leader's last pass found; nothing before the first.
pub async fn status(db: impl PgExecutor<'_>) -> Result<Status, sqlx::Error> {
    let found = sqlx::query_scalar::<_, Json<Status>>("SELECT status FROM cloudflare_status")
        .fetch_optional(db)
        .await?;
    Ok(found.map_or_default(|status| status.0))
}

pub async fn put_status(
    db: impl PgExecutor<'_>,
    status: &Status,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "INSERT INTO cloudflare_status (status, at) VALUES ($1, $2)
         ON CONFLICT (id) DO UPDATE SET status = excluded.status, at = excluded.at",
    )
    .bind(Json(status))
    .bind(now)
    .execute(db)
    .await
    .map(drop)
}
