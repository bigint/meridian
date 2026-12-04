//! What Meridian keeps about Cloudflare: the account the token works in
//! (`cloudflare`), the tunnel (`tunnel`), and the DNS records it made
//! (`dns_records`), with the domains those records are for.

use sqlx::SqliteExecutor;
use time::OffsetDateTime;

/// The tunnel as Meridian last knew it.
#[derive(Clone, Debug)]
pub struct TunnelRow {
    /// The account it was made in.
    pub account_id: String,
    /// The name Meridian gave it, chosen before Cloudflare made it.
    pub name: String,
    /// Cloudflare's id; `None` until Cloudflare made it.
    pub tunnel_id: Option<String>,
    /// Cloudflare's word for it at the last check.
    pub status: Option<String>,
    pub connections: i64,
    /// Why the last check or make failed.
    pub error: Option<String>,
    pub checked_at: Option<OffsetDateTime>,
}

/// A DNS record Meridian made.
#[derive(Clone, Debug)]
pub struct DnsRow {
    pub id: i64,
    pub zone_id: String,
    pub name: String,
    pub record_id: String,
    pub content: String,
    pub service_id: Option<i64>,
}

/// A service's domain.
#[derive(Clone, Debug)]
pub struct DomainRow {
    pub service_id: i64,
    pub name: String,
}

/// A domain with the service and project it serves.
#[derive(Clone, Debug)]
pub struct OwnedDomain {
    pub name: String,
    pub service_id: i64,
    pub service_name: String,
    pub project_id: i64,
    pub project_name: String,
}

/// The account the token works in, once one is kept.
pub async fn account(db: impl SqliteExecutor<'_>) -> Result<Option<String>, sqlx::Error> {
    sqlx::query_scalar!("SELECT account_id FROM cloudflare WHERE id = 1")
        .fetch_optional(db)
        .await
}

/// Keeps `account_id` as the account the token works in.
pub async fn put_account(
    db: impl SqliteExecutor<'_>,
    account_id: &str,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let at = now.unix_timestamp();
    sqlx::query!(
        "INSERT INTO cloudflare (id, account_id, updated_at) VALUES (1, ?, ?)
         ON CONFLICT (id) DO UPDATE SET account_id = excluded.account_id, updated_at = excluded.updated_at",
        account_id,
        at
    )
    .execute(db)
    .await
    .map(drop)
}

pub async fn delete_account(db: impl SqliteExecutor<'_>) -> Result<(), sqlx::Error> {
    sqlx::query!("DELETE FROM cloudflare")
        .execute(db)
        .await
        .map(drop)
}

/// The tunnel, if Meridian has named one.
pub async fn tunnel(db: impl SqliteExecutor<'_>) -> Result<Option<TunnelRow>, sqlx::Error> {
    sqlx::query_as!(
        TunnelRow,
        r#"SELECT account_id, name, tunnel_id, status, connections, error,
                  checked_at AS "checked_at: OffsetDateTime"
           FROM tunnel WHERE id = 1"#
    )
    .fetch_optional(db)
    .await
}

/// Names a tunnel in `account_id` before Cloudflare makes it.
pub async fn create_tunnel(
    db: impl SqliteExecutor<'_>,
    account_id: &str,
    name: &str,
    now: OffsetDateTime,
) -> Result<TunnelRow, sqlx::Error> {
    let at = now.unix_timestamp();
    sqlx::query_as!(
        TunnelRow,
        r#"INSERT INTO tunnel (id, account_id, name, created_at, updated_at) VALUES (1, ?, ?, ?, ?)
           RETURNING account_id, name, tunnel_id, status, connections, error,
                     checked_at AS "checked_at: OffsetDateTime""#,
        account_id,
        name,
        at,
        at
    )
    .fetch_one(db)
    .await
}

/// Keeps the id Cloudflare gave the tunnel and its sealed connector token,
/// clearing its error; both `None` forget a tunnel Cloudflare deleted.
pub async fn set_tunnel_made(
    db: impl SqliteExecutor<'_>,
    tunnel_id: Option<&str>,
    token: Option<&[u8]>,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let at = now.unix_timestamp();
    sqlx::query!(
        "UPDATE tunnel SET tunnel_id = ?, token = ?, error = NULL, updated_at = ? WHERE id = 1",
        tunnel_id,
        token,
        at
    )
    .execute(db)
    .await
    .map(drop)
}

/// Keeps what the last check found.
pub async fn set_tunnel_status(
    db: impl SqliteExecutor<'_>,
    status: Option<&str>,
    connections: i64,
    error: Option<&str>,
    checked_at: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let at = checked_at.unix_timestamp();
    sqlx::query!(
        "UPDATE tunnel SET status = ?, connections = ?, error = ?, checked_at = ? WHERE id = 1",
        status,
        connections,
        error,
        at
    )
    .execute(db)
    .await
    .map(drop)
}

pub async fn delete_tunnel(db: impl SqliteExecutor<'_>) -> Result<(), sqlx::Error> {
    sqlx::query!("DELETE FROM tunnel")
        .execute(db)
        .await
        .map(drop)
}

/// Every record Meridian made, by name.
pub async fn dns_records(db: impl SqliteExecutor<'_>) -> Result<Vec<DnsRow>, sqlx::Error> {
    sqlx::query_as!(
        DnsRow,
        "SELECT id, zone_id, name, record_id, content, service_id FROM dns_records ORDER BY name"
    )
    .fetch_all(db)
    .await
}

/// A record Meridian made or changed.
pub struct NewRecord<'a> {
    pub zone_id: &'a str,
    pub name: &'a str,
    pub record_id: &'a str,
    pub content: &'a str,
    pub service_id: i64,
}

pub async fn put_dns_record(
    db: impl SqliteExecutor<'_>,
    record: NewRecord<'_>,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let at = now.unix_timestamp();
    sqlx::query!(
        "INSERT INTO dns_records (zone_id, name, record_id, content, service_id, updated_at)
         VALUES (?, ?, ?, ?, ?, ?)
         ON CONFLICT (zone_id, name) DO UPDATE SET record_id = excluded.record_id,
           content = excluded.content, service_id = excluded.service_id,
           updated_at = excluded.updated_at",
        record.zone_id,
        record.name,
        record.record_id,
        record.content,
        record.service_id,
        at
    )
    .execute(db)
    .await
    .map(drop)
}

pub async fn delete_dns_record(db: impl SqliteExecutor<'_>, id: i64) -> Result<(), sqlx::Error> {
    sqlx::query!("DELETE FROM dns_records WHERE id = ?", id)
        .execute(db)
        .await
        .map(drop)
}

pub async fn delete_dns_records(db: impl SqliteExecutor<'_>) -> Result<(), sqlx::Error> {
    sqlx::query!("DELETE FROM dns_records")
        .execute(db)
        .await
        .map(drop)
}

/// Every service's domains, each service's in the order they were added.
pub async fn domains(db: impl SqliteExecutor<'_>) -> Result<Vec<DomainRow>, sqlx::Error> {
    sqlx::query_as!(
        DomainRow,
        "SELECT service_id, name FROM service_domains ORDER BY service_id, id"
    )
    .fetch_all(db)
    .await
}

/// Every service's domains with the service and project they serve, by
/// name.
pub async fn owned_domains(db: impl SqliteExecutor<'_>) -> Result<Vec<OwnedDomain>, sqlx::Error> {
    sqlx::query_as!(
        OwnedDomain,
        "SELECT service_domains.name, services.id AS service_id, services.name AS service_name,
                projects.id AS project_id, projects.name AS project_name
         FROM service_domains
         JOIN services ON services.id = service_domains.service_id
         JOIN projects ON projects.id = services.project_id
         ORDER BY service_domains.name"
    )
    .fetch_all(db)
    .await
}
