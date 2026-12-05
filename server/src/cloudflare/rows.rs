//! What Meridian keeps about Cloudflare: the account the token works in
//! (`cloudflare`), the tunnel (`tunnel`), the connectors the nodes report
//! running (`tunnel_connectors`) and when each node last reported them
//! (`tunnel_reports`), and the DNS records it made (`dns_records`), with
//! the domains those records are for.

use meridian_proto::node::Connector;
use sqlx::{PgConnection, PgExecutor};
use time::OffsetDateTime;
use uuid::Uuid;

/// The tunnel as Meridian last knew it.
#[derive(Clone, Debug, sqlx::FromRow)]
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
    /// When its token was last set (see [`set_tunnel_made`]).
    pub updated_at: OffsetDateTime,
}

/// A tunnel connector a node reported running.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct ReportedConnector {
    /// The node that runs it.
    pub server_id: Uuid,
    /// Whether that node is live: not removed, and still a node.
    pub live: bool,
    /// The SHA-256 of the token it runs.
    pub token_hash: String,
}

/// A DNS record Meridian made.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct DnsRow {
    pub id: Uuid,
    pub zone_id: String,
    pub name: String,
    pub record_id: String,
    pub content: String,
    pub service_id: Option<Uuid>,
}

/// A service's domain.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct DomainRow {
    pub service_id: Uuid,
    pub name: String,
}

/// A domain with the service and project it serves.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct OwnedDomain {
    pub name: String,
    pub service_id: Uuid,
    pub service_name: String,
    pub project_id: Uuid,
    pub project_name: String,
}

/// The account the token works in, once one is kept.
pub async fn account(db: impl PgExecutor<'_>) -> Result<Option<String>, sqlx::Error> {
    sqlx::query_scalar::<_, String>("SELECT account_id FROM cloudflare WHERE id = 1")
        .fetch_optional(db)
        .await
}

/// Keeps `account_id` as the account the token works in.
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

/// The tunnel, if Meridian has named one.
pub async fn tunnel(db: impl PgExecutor<'_>) -> Result<Option<TunnelRow>, sqlx::Error> {
    sqlx::query_as::<_, TunnelRow>(
        "SELECT account_id, name, tunnel_id, status, connections, error, checked_at,
                updated_at
         FROM tunnel WHERE id = 1",
    )
    .fetch_optional(db)
    .await
}

/// Names a tunnel in `account_id` before Cloudflare makes it.
pub async fn create_tunnel(
    db: impl PgExecutor<'_>,
    account_id: &str,
    name: &str,
    now: OffsetDateTime,
) -> Result<TunnelRow, sqlx::Error> {
    sqlx::query_as::<_, TunnelRow>(
        "INSERT INTO tunnel (id, account_id, name, created_at, updated_at) VALUES (1, $1, $2, $3, $4)
         RETURNING account_id, name, tunnel_id, status, connections, error, checked_at,
           updated_at",
    )
    .bind(account_id)
    .bind(name)
    .bind(now)
    .bind(now)
    .fetch_one(db)
    .await
}

/// Keeps the id Cloudflare gave the tunnel and its sealed connector token,
/// clearing its error; both `None` forget a tunnel Cloudflare deleted. Only this moves
/// the row's `updated_at`, so that is when its token was last set (see
/// [`rotation_due`]).
pub async fn set_tunnel_made(
    db: impl PgExecutor<'_>,
    tunnel_id: Option<&str>,
    token: Option<&[u8]>,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "UPDATE tunnel SET tunnel_id = $1, token = $2, error = NULL, updated_at = $3 WHERE id = 1",
    )
    .bind(tunnel_id)
    .bind(token)
    .bind(now)
    .execute(db)
    .await
    .map(drop)
}

/// Whether a node was removed, or one of its agent tokens revoked, since the
/// tunnel's token was last set: the node had the token, and with it could
/// serve the tunnel's traffic, so the token must change. (A re-join revokes
/// the old install's tokens too, so it changes the token as well.)
pub async fn rotation_due(db: impl PgExecutor<'_>) -> Result<bool, sqlx::Error> {
    sqlx::query_scalar::<_, bool>(
        "SELECT EXISTS (
           SELECT 1 FROM servers, tunnel
           WHERE tunnel.id = 1 AND tunnel.token IS NOT NULL
             AND servers.roles @> '[\"node\"]'
             AND (servers.deleted_at > tunnel.updated_at
                  OR EXISTS (SELECT 1 FROM agent_tokens
                             WHERE agent_tokens.server_id = servers.id
                               AND agent_tokens.revoked_at > tunnel.updated_at))
         )",
    )
    .fetch_one(db)
    .await
}

/// Every connector a node reported running, live or removed, by
/// Cloudflare's client id for it.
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

/// When each live node last reported its connectors, on Meridian's clock:
/// `None` for one that never did. A node is live when it isn't removed and
/// is still a node.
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

/// Keeps `connectors` as every connector node `server_id` runs, in place of
/// those it reported before, and `now` as when it reported them. A
/// connector another node reported is the reporting node's from now on.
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

/// Keeps what the last check found.
pub async fn set_tunnel_status(
    db: impl PgExecutor<'_>,
    status: Option<&str>,
    connections: i64,
    error: Option<&str>,
    checked_at: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let at = checked_at;
    sqlx::query(
        "UPDATE tunnel SET status = $1, connections = $2, error = $3, checked_at = $4 WHERE id = 1",
    )
    .bind(status)
    .bind(connections)
    .bind(error)
    .bind(at)
    .execute(db)
    .await
    .map(drop)
}

pub async fn delete_tunnel(db: impl PgExecutor<'_>) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM tunnel")
        .execute(db)
        .await
        .map(drop)
}

/// Every record Meridian made, by name.
pub async fn dns_records(db: impl PgExecutor<'_>) -> Result<Vec<DnsRow>, sqlx::Error> {
    sqlx::query_as::<_, DnsRow>(
        "SELECT id, zone_id, name, record_id, content, service_id FROM dns_records ORDER BY name",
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
    pub service_id: Uuid,
}

/// Keeps a record Meridian made. A service deleted since the pass read it
/// is kept as none, so the next pass deletes the record rather than losing
/// it.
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

/// Every service's domains, each service's in the order they were added.
pub async fn domains(db: impl PgExecutor<'_>) -> Result<Vec<DomainRow>, sqlx::Error> {
    sqlx::query_as::<_, DomainRow>(
        "SELECT service_id, name FROM service_domains ORDER BY service_id, id",
    )
    .fetch_all(db)
    .await
}

/// Every service's domains with the service and project they serve, by
/// name.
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
