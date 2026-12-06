//! What a node reported about its units, kept, and the deployments it
//! settles; and the sweep that settles the ones no report moves.

use std::collections::{BTreeSet, HashMap, HashSet};
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use std::time::Duration;
use uuid::Uuid;

use meridian_proto::node::{
    Connector, MAX_CONNECTORS, MAX_ERROR_BYTES, MAX_KEY_BYTES, PROXY_PEER_PORT, Report,
    UNIT_TIMEOUT, UnitReport, UnitStatus, tailnet_name,
};
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::{DesiredError, Started, contains, heard_since, key, node_heard, node_seen, service_of};
use crate::cloudflare;
use crate::deployments::{self, Status, truncate};
use crate::join::subnet;
use crate::placement::{self, Fleet, Targets};
use crate::servers::Server;
use crate::service;
use crate::store::{Store, Tx};

/// How often [`sweep`] runs.
pub const SWEEP_EVERY: Duration = Duration::from_secs(15);
/// How long a deployment may deploy, from when its image was ready or this
/// process started, whichever is later, before [`sweep`] fails it once none
/// of its nodes is still working through its units.
const DEPLOY_TIMEOUT: Duration = Duration::from_mins(30);
/// The error of a deployment [`sweep`] failed for taking too long.
const TIMED_OUT: &str = "Not every node finished it in 30 minutes.";

/// A node's word on one unit, as `unit_reports` keeps it.
#[derive(sqlx::FromRow)]
struct Reported {
    server_id: Uuid,
    #[sqlx(try_from = "String")]
    status: UnitStatus,
    error: Option<String>,
}

/// Keeps what `server` reported about its units, with the address of the
/// container serving each when it is on the node's own container subnet,
/// and moves their deployments on (see [`settle`]). It also keeps where
/// the node's proxy is, when that is on the node's own container subnet,
/// and the tunnel connectors it runs, by which the Cloudflare reconciler
/// tells whose each of the tunnel's connectors is, and notes the node as
/// seen, as a fetch does: a node reports as it
/// deploys, and fetches only between deploys. `started` is when this
/// process started (see [`super::heard_since`]). It says whether anything
/// moved.
///
/// A node's word is kept as it is only for units of services that target
/// it (see `Units::status`), since a unit with a container serving it
/// routes its service's traffic to the node.
pub async fn record(
    store: &Store,
    server: &Server,
    report: &Report,
    now: OffsetDateTime,
    started: Started,
) -> Result<bool, DesiredError> {
    let server_id = server.id;
    let proxy = proxy_address(server, report.proxy.as_deref());
    let mut moved = false;
    let mut tx = store.write().await?;
    node_seen(&mut tx, server, now).await?;
    let targets = Targets::load(&mut tx).await?;
    let units = Units::load(&mut tx, server_id, &targets).await?;
    moved |= note_server(&mut tx, server, report, proxy).await?;
    if server.deleted_at.is_none()
        && let Some(reported) = &report.connectors
    {
        let connectors = connectors(reported);
        cloudflare::rows::put_connectors(&mut tx, server_id, &connectors, now).await?;
    }
    let mut settling = BTreeSet::new();
    for unit in &report.units {
        if unit.key.is_empty() || unit.key.len() > MAX_KEY_BYTES {
            continue;
        }
        let Some((status, placed)) = units.status(&mut tx, unit).await? else {
            continue;
        };
        let (error, address) = if placed {
            (
                unit.error
                    .as_deref()
                    .map(|error| truncate(error, MAX_ERROR_BYTES)),
                unit_address(server, unit.address.as_deref()),
            )
        } else {
            (Some(NOT_PLACED), None)
        };
        sqlx::query(
            "INSERT INTO unit_reports
               (server_id, unit_key, deployment_id, status, error, address, reported_at)
             VALUES ($1, $2, $3, $4, $5, $6, $7)
             ON CONFLICT (server_id, unit_key) DO UPDATE SET deployment_id = excluded.deployment_id,
               status = excluded.status, error = excluded.error, address = excluded.address,
               reported_at = excluded.reported_at",
        )
        .bind(server_id)
        .bind(&unit.key)
        .bind(unit.deployment)
        .bind(status.as_str())
        .bind(error)
        .bind(address)
        .bind(now)
        .execute(&mut *tx)
        .await?;
        if placed && matches!(status, UnitStatus::Succeeded | UnitStatus::Failed) {
            settling.insert(unit.deployment);
        }
    }
    for id in settling {
        moved |= settle(&mut tx, &targets.fleet, id, now, started, false).await?;
    }
    tx.commit().await?;
    Ok(moved)
}

/// Settles what no report moves, and says whether anything moved: places
/// the services that have nowhere to run (see `placement::repin`), and settles every deployment
/// still deploying again, so a node gone stale mid-deploy no longer holds
/// one back, failing each one [`DEPLOY_TIMEOUT`] overdue that no node is
/// still working toward. A deployment's wait counts from no earlier than
/// when this process `started` (see [`super::heard_since`]): nodes that
/// finished it while Meridian was down say so once they reach it again.
pub async fn sweep(
    store: &Store,
    now: OffsetDateTime,
    started: Started,
) -> Result<bool, DesiredError> {
    let repinned = placement::repin(store, now).await? > 0;
    super::volumes::sweep(store).await;
    // A build's image is ready at about its builder's last word; any other
    // deployment's when it was made.
    let deploying = sqlx::query_as::<_, (Uuid, bool)>(
        "SELECT id, GREATEST(COALESCE(heard_at, started_at, created_at), $1) < $2
         FROM deployments WHERE status = 'deploying' ORDER BY id",
    )
    .bind(started.at)
    .bind(now - DEPLOY_TIMEOUT)
    .fetch_all(store.read())
    .await?;
    if deploying.is_empty() {
        return Ok(repinned);
    }
    let mut tx = store.write().await?;
    let fleet = Fleet::load(&mut tx).await?;
    let mut moved = repinned;
    for (id, overdue) in deploying {
        moved |= settle(&mut tx, &fleet, id, now, started, overdue).await?;
    }
    tx.commit().await?;
    Ok(moved)
}

/// Moves deployment `id` on, while it deploys, from what its target nodes
/// reported (its own nodes, and with its own settings' volume only the
/// first). It fails as soon as one of them failed it, with
/// that node's error, and the previous active deployment keeps serving. It
/// goes active once every counted target node succeeded with it, at least
/// one: the service's earlier active deployment is removed, and its earlier
/// ones still deploying, which never went live, are cancelled, and its nodes
/// become the service's. Under a newer
/// active deployment it never goes live, and is cancelled itself. A target
/// node counts while its meridian-node is heard from, or is busy applying
/// any unit (see [`node_counts`]); one that isn't never holds it back,
/// whatever its snapshots say. One `overdue` (see [`sweep`]) fails once no
/// counted target node that hasn't finished it is busy: a node applies its
/// units one at a time, so one still busy comes to this one's after.
/// `started` is when this process started (see [`super::heard_since`]). It
/// says whether the deployment moved.
async fn settle(
    conn: &mut PgConnection,
    fleet: &Fleet,
    id: Uuid,
    now: OffsetDateTime,
    started: Started,
    overdue: bool,
) -> Result<bool, sqlx::Error> {
    let Some(d) = deployments::get(&mut *conn, id).await? else {
        return Ok(false);
    };
    if d.status != Status::Deploying {
        return Ok(false);
    }
    let Some(svc) = service::get(&mut *conn, d.service_id).await? else {
        return Ok(false);
    };
    let targets = fleet.targets(svc.id, d.nodes.as_deref(), d.settings.has_volume());
    let reports = sqlx::query_as::<_, Reported>(
        "SELECT server_id, status, error FROM unit_reports
         WHERE unit_key = $1 AND deployment_id = $2 AND error IS DISTINCT FROM $3
         ORDER BY server_id",
    )
    .bind(key(svc.id))
    .bind(d.id)
    .bind(NOT_PLACED)
    .fetch_all(&mut *conn)
    .await?;
    let failed = reports
        .iter()
        .find(|r| r.status == UnitStatus::Failed && targets.contains(&r.server_id));
    if let Some(failed) = failed {
        let node = fleet
            .node(failed.server_id)
            .map_or("a node", |n| n.name.as_str());
        let why = failed.error.as_deref().unwrap_or("its unit didn't deploy");
        let error = format!("On {node}: {why}");
        deployments::set_status(&mut *conn, d.id, Status::Failed, Some(&error), now).await?;
        return Ok(true);
    }
    let succeeded: HashSet<Uuid> = reports
        .iter()
        .filter(|r| r.status == UnitStatus::Succeeded)
        .map(|r| r.server_id)
        .collect();
    // A node applying any unit holds it back while it is quiet: it applies
    // its units one at a time, so one busy with another service's unit
    // comes to this one's after. It reports as it starts each unit, and one
    // unit's apply takes at most UNIT_TIMEOUT, so a unit it started longer
    // ago than that was cut short: it died, or was restarted and moved on.
    let busy: HashSet<Uuid> = sqlx::query_scalar::<_, Uuid>(
        "SELECT DISTINCT server_id FROM unit_reports
         WHERE status = 'applying' AND server_id = ANY($1)
           AND CASE WHEN reported_at >= $4 THEN GREATEST(reported_at, $2) ELSE reported_at END > $3",
    )
    .bind(&targets[..])
    .bind(started.at)
    .bind(now - UNIT_TIMEOUT)
    .bind(started.alive_from(UNIT_TIMEOUT))
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .collect();
    let counted: Vec<Uuid> = targets
        .into_iter()
        .filter(|id| {
            fleet
                .node(*id)
                .is_some_and(|n| node_counts(n, busy.contains(id), now, started))
        })
        .collect();
    if counted.is_empty() || !counted.iter().all(|id| succeeded.contains(id)) {
        let working = counted
            .iter()
            .any(|id| busy.contains(id) && !succeeded.contains(id));
        if !overdue || working {
            return Ok(false);
        }
        deployments::set_status(&mut *conn, d.id, Status::Failed, Some(TIMED_OUT), now).await?;
        return Ok(true);
    }
    // A newer active deployment wins: one service, one active.
    let newer = sqlx::query_scalar::<_, i64>(
        "SELECT COUNT(*) FROM deployments WHERE service_id = $1 AND id > $2 AND status = 'active'",
    )
    .bind(svc.id)
    .bind(d.id)
    .fetch_one(&mut *conn)
    .await?;
    if newer > 0 {
        deployments::set_status(&mut *conn, d.id, Status::Cancelled, None, now).await?;
        return Ok(true);
    }
    go_live(conn, &d, now).await?;
    Ok(true)
}

/// Makes deployment `d` its service's active one: the earlier active one is
/// removed, the earlier ones still deploying are cancelled, and the nodes
/// it runs on become the service's.
async fn go_live(
    conn: &mut PgConnection,
    d: &deployments::Deployment,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "UPDATE deployments SET status = 'active', finished_at = $1 WHERE id = $2 AND status = 'deploying'",
    )
    .bind(now)
    .bind(d.id)
    .execute(&mut *conn)
    .await?;
    sqlx::query(
        "UPDATE deployments
         SET status = CASE status WHEN 'active' THEN 'removed' ELSE 'cancelled' END,
           finished_at = $1
         WHERE service_id = $2 AND status IN ('active', 'deploying') AND id < $3",
    )
    .bind(now)
    .bind(d.service_id)
    .bind(d.id)
    .execute(&mut *conn)
    .await?;
    // The nodes it runs on are the service's now: a later deployment that
    // moves nothing runs there too.
    if let Some(nodes) = &d.nodes {
        placement::set_nodes(&mut *conn, d.service_id, nodes, now).await?;
    }
    Ok(())
}

/// Whether a deployment waits for `node`: its meridian-node is heard from
/// (see [`node_heard`]), or it is `busy`, applying a unit, any unit, it
/// reported starting within [`UNIT_TIMEOUT`]. A busy meridian-node neither
/// fetches nor reports while it applies a unit (a pull, a health check, a
/// drain and a stop that can take minutes), and applies them one at a
/// time, so a slow unit of another service still holds this deployment
/// until the node comes to its own. It reports as it starts each unit, so a
/// live node counts for as long as it works through its units, and one that
/// died mid-apply holds deployments back for one unit's longest.
/// `servers.last_seen_at` doesn't count: the snapshot agent sets it, and
/// it keeps reporting while meridian-node is down.
fn node_counts(node: &Server, busy: bool, now: OffsetDateTime, started: Started) -> bool {
    // A busy node's own last word is within one unit's longest apply too: an
    // 'applying' row outliving its node's silence was left by one gone.
    let working = busy
        && heard_since(node.node_seen_at, started, UNIT_TIMEOUT)
            .is_some_and(|seen| now - seen < UNIT_TIMEOUT);
    working || node_heard(node.node_seen_at, now, started)
}

/// The error a unit Meridian never placed on the node is kept with, whatever
/// the node says: [`ran_on`] reads it.
pub const NOT_PLACED: &str = "Meridian doesn't place this unit on this server";

/// Whether `service` runs on `server`, or did: the node reported its
/// unit and Meridian placed it there, or the service targets the node now.
/// A node's telemetry is taken only for such services; container labels,
/// which anything on the node can set, don't count.
pub async fn ran_on(
    conn: &mut PgConnection,
    server: Uuid,
    service: Uuid,
) -> Result<bool, sqlx::Error> {
    let reported = sqlx::query_scalar::<_, bool>(
        "SELECT EXISTS (SELECT 1 FROM unit_reports
                        WHERE server_id = $1 AND unit_key = $2
                          AND error IS DISTINCT FROM $3)",
    )
    .bind(server)
    .bind(key(service))
    .bind(NOT_PLACED)
    .fetch_one(&mut *conn)
    .await?;
    if reported {
        return Ok(true);
    }
    Ok(Targets::of_service(conn, service)
        .await?
        .runs(service, server))
}

/// What a node may report about: the services that target it or are held
/// on it, and the units it was told to remove.
struct Units {
    /// The services that target the node or are held on it.
    placed: HashSet<Uuid>,
    /// The node's units as last reported: their status, and whether
    /// Meridian placed them there (their error isn't [`NOT_PLACED`]).
    reported: HashMap<String, (String, bool)>,
}

impl Units {
    async fn load(
        conn: &mut PgConnection,
        server_id: Uuid,
        targets: &Targets,
    ) -> Result<Self, sqlx::Error> {
        // A node holding a service's active deployment while a newer one
        // deploys elsewhere still runs it as Meridian placed it.
        let placed = targets
            .on(server_id)
            .into_iter()
            .chain(targets.held_on(server_id))
            .collect();
        let reported = sqlx::query_as::<_, (String, String, bool)>(
            "SELECT unit_key, status, error IS DISTINCT FROM $2
               FROM unit_reports WHERE server_id = $1",
        )
        .bind(server_id)
        .bind(NOT_PLACED)
        .fetch_all(&mut *conn)
        .await?
        .into_iter()
        .map(|(key, status, placed)| (key, (status, placed)))
        .collect();
        Ok(Self { placed, reported })
    }

    /// The status `unit` is kept with, and whether Meridian placed it on the
    /// node, so the node's own error is kept with it; `None` when it isn't
    /// kept:
    /// - the unit of a service that targets the node, for one of that
    ///   service's deployments, as reported;
    /// - a unit the node is removing, only as removed or failed, placed as
    ///   it was;
    /// - any other unit the node runs, as failed and not placed, so the
    ///   node is told to remove it (a service moved, deleted or no longer
    ///   allowed on the node before the node's first word), no route ever
    ///   leads to it, and its telemetry isn't taken.
    async fn status(
        &self,
        conn: &mut PgConnection,
        unit: &UnitReport,
    ) -> Result<Option<(UnitStatus, bool)>, sqlx::Error> {
        let Some(service) = service_of(&unit.key).filter(|id| unit.key == key(*id)) else {
            return Ok(None);
        };
        if self.placed.contains(&service) {
            let of_service = sqlx::query_scalar::<_, bool>(
                "SELECT EXISTS (SELECT 1 FROM deployments WHERE id = $1 AND service_id = $2)",
            )
            .bind(unit.deployment)
            .bind(service)
            .fetch_one(conn)
            .await?;
            return Ok(of_service.then_some((unit.status, true)));
        }
        let removing = self
            .reported
            .get(&unit.key)
            .filter(|(status, _)| status != UnitStatus::Removed.as_str());
        Ok(match (unit.status, removing) {
            (UnitStatus::Removed | UnitStatus::Failed, Some(&(_, placed))) => {
                Some((unit.status, placed))
            }
            (UnitStatus::Removed, None) | (_, Some(_)) => None,
            (_, None) => Some((UnitStatus::Failed, false)),
        })
    }
}

/// Keeps what the report says of the server itself: its proxy's peer
/// listener, `proxy`, already checked, and its tailnet name and address.
/// Says whether anything the other
/// servers' desired states hold of it moved: the proxy's address, the name
/// the other servers and image references reach it at, or the address a
/// control node's proxy forwards from, which the other nodes' proxies trust.
async fn note_server(
    tx: &mut Tx,
    server: &Server,
    report: &Report,
    proxy: Option<String>,
) -> Result<bool, sqlx::Error> {
    let mut moved = false;
    if let Some(proxy) = proxy {
        moved |= set(tx, server.id, PROXY_ADDRESS, proxy).await?;
    }
    if let Some(name) = report.tailnet_name.as_deref().and_then(tailnet_name) {
        moved |= set(tx, server.id, TAILNET_NAME, name).await?;
    }
    if let Some(ip) = report.tailnet_ip.as_deref().and_then(tailnet_ip) {
        moved |= set(tx, server.id, TAILNET_IP, ip).await?;
    }
    Ok(moved)
}

const PROXY_ADDRESS: &str =
    "UPDATE servers SET proxy_address = $1 WHERE id = $2 AND proxy_address IS DISTINCT FROM $1";
const TAILNET_NAME: &str =
    "UPDATE servers SET tailnet_name = $1 WHERE id = $2 AND tailnet_name IS DISTINCT FROM $1";
const TAILNET_IP: &str =
    "UPDATE servers SET tailnet_ip = $1 WHERE id = $2 AND tailnet_ip IS DISTINCT FROM $1";

/// Runs `update`, one of the statements above, which sets a column of
/// server `id` to `value` unless it holds it already, and says whether it
/// changed.
async fn set<T>(tx: &mut Tx, id: Uuid, update: &'static str, value: T) -> Result<bool, sqlx::Error>
where
    T: for<'q> sqlx::Encode<'q, sqlx::Postgres> + sqlx::Type<sqlx::Postgres> + Send,
{
    let changed = sqlx::query(update)
        .bind(value)
        .bind(id)
        .execute(&mut **tx)
        .await?
        .rows_affected();
    Ok(changed > 0)
}

/// The reported proxy address when it is an address on the node's own
/// container subnet, at the proxy's peer port; else none.
fn proxy_address(server: &Server, reported: Option<&str>) -> Option<String> {
    if server.deleted_at.is_some() {
        return None;
    }
    let addr = reported?.parse::<SocketAddr>().ok()?;
    let on_subnet = server
        .node_index
        .is_some_and(|node| contains(&subnet(node), addr.ip()));
    (on_subnet && addr.port() == PROXY_PEER_PORT).then(|| addr.to_string())
}

/// The reported tailnet address when it is one: an IPv4 address in
/// Tailscale's 100.64.0.0/10.
fn tailnet_ip(reported: &str) -> Option<String> {
    let ip = reported.trim().parse::<Ipv4Addr>().ok()?;
    let [a, b, ..] = ip.octets();
    (a == 100 && (64..128).contains(&b)).then(|| ip.to_string())
}

/// The reported connectors that are well formed, each once, at most
/// [`MAX_CONNECTORS`]: a UUID, as cloudflared makes its connector id, with
/// a SHA-256 in lowercase hex.
fn connectors(reported: &[Connector]) -> Vec<Connector> {
    let uuid = |id: &str| {
        id.len() == 36
            && id.char_indices().all(|(at, c)| match at {
                8 | 13 | 18 | 23 => c == '-',
                _ => c.is_ascii_hexdigit(),
            })
    };
    let sha256 = |hash: &str| {
        hash.len() == 64
            && hash
                .bytes()
                .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
    };
    let mut seen = HashSet::new();
    reported
        .iter()
        .filter(|c| uuid(&c.id) && sha256(&c.token_hash))
        .filter(|c| seen.insert(c.id.to_ascii_lowercase()))
        .take(MAX_CONNECTORS)
        .map(|c| Connector {
            id: c.id.to_ascii_lowercase(),
            token_hash: c.token_hash.clone(),
        })
        .collect()
}

/// The reported address of a unit's container when it is an IPv4 address
/// on the node's own container subnet; else none.
fn unit_address(server: &Server, reported: Option<&str>) -> Option<String> {
    if server.deleted_at.is_some() {
        return None;
    }
    let ip = reported?.parse::<IpAddr>().ok()?;
    let on_subnet = server
        .node_index
        .is_some_and(|node| contains(&subnet(node), ip));
    on_subnet.then(|| ip.to_string())
}
