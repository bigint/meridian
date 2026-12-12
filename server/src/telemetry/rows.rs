//! Only the service is taken from a row: anything on a node can set container labels.

use meridian_proto::agent::telemetry::{ContainerRow, HostRow, HttpRow, Ids, LogRow, LogStream};
use serde::Serialize;
use serde::de::DeserializeOwned;
use time::OffsetDateTime;
use time::format_description::FormatItem;
use time::macros::format_description;
use uuid::Uuid;

use super::levels::{Attributes, clip, level};
use super::resolve::Resolver;
use crate::store::Store;
use crate::world::World;

pub const MAX_MESSAGE: usize = 8 << 10;
const MAX_PATH: usize = 2 << 10;
const MAX_USER_AGENT: usize = 512;
const MAX_TRACE: usize = 256;
const MAX_SHORT: usize = 1 << 10;
// As the proxy and `docker ps` show them.
const REPLICA_LEN: usize = 12;

const SECONDS: &[FormatItem<'static>] =
    format_description!("[year]-[month]-[day] [hour]:[minute]:[second]");
const MILLIS: &[FormatItem<'static>] =
    format_description!("[year]-[month]-[day] [hour]:[minute]:[second].[subsecond digits:3]");
const NANOS: &[FormatItem<'static>] =
    format_description!("[year]-[month]-[day] [hour]:[minute]:[second].[subsecond digits:9]");

pub struct Convert<'a> {
    pub server: Uuid,
    pub store: &'a Store,
    pub resolver: &'a Resolver,
    /// Each service's project is read here, so rows follow a service moved to another project.
    pub world: &'a World,
}

#[derive(Debug, Default)]
pub struct Converted {
    pub rows: Vec<u8>,
    pub skipped: usize,
}

enum RowError {
    Bad,
    Store(sqlx::Error),
}

impl From<sqlx::Error> for RowError {
    fn from(err: sqlx::Error) -> Self {
        Self::Store(err)
    }
}

fn timestamp(ts: OffsetDateTime) -> Result<OffsetDateTime, RowError> {
    let ts = ts.to_offset(time::UtcOffset::UTC);
    if (1970..=2105).contains(&ts.year()) {
        Ok(ts)
    } else {
        Err(RowError::Bad)
    }
}

fn format(ts: OffsetDateTime, format: &[FormatItem<'_>]) -> String {
    // A UTC time with a fixed description always formats.
    ts.format(format).unwrap_or_default()
}

fn replica(container: &str) -> String {
    clip(container, REPLICA_LEN).to_owned()
}

impl Convert<'_> {
    /// A row with no service is the node's own, such as the proxy's. One for a service that never
    /// ran here is skipped, so a node can't file rows under another's.
    async fn project(&self, service: Uuid) -> Result<Uuid, RowError> {
        if service.is_nil() {
            return Ok(Uuid::nil());
        }
        let project = self
            .world
            .service(service)
            .map_or_else(Uuid::nil, |svc| svc.named.project_id);
        if project.is_nil()
            || !self
                .resolver
                .runs_on(self.store, self.server, service)
                .await?
        {
            return Err(RowError::Bad);
        }
        Ok(project)
    }

    async fn ids(&self, ids: Ids) -> Result<(Uuid, Uuid), RowError> {
        let project = self.project(ids.service).await?;
        if ids.service.is_nil() || ids.deployment.is_nil() {
            return Ok((project, Uuid::nil()));
        }
        let of = self.resolver.deployment(self.store, ids.deployment).await?;
        let deployment = if of == ids.service {
            ids.deployment
        } else {
            Uuid::nil()
        };
        Ok((project, deployment))
    }

    pub fn hosts(&self, body: &[u8]) -> Result<Converted, sqlx::Error> {
        let (rows, mut out) = parse::<HostRow>(body);
        for r in rows {
            out.push(timestamp(r.ts).map(|ts| HostOut {
                ts: format(ts, SECONDS),
                server_id: self.server,
                cpu_cores: r.cpu_cores,
                cores: r.cores,
                mem_used: r.mem_used,
                mem_total: r.mem_total,
                load1: r.load1,
                disk_used: r.disk_used.unwrap_or(0),
                net_rx: r.net_rx,
                net_tx: r.net_tx,
            }))?;
        }
        Ok(out)
    }

    pub async fn containers(&self, body: &[u8]) -> Result<Converted, sqlx::Error> {
        let (rows, mut out) = parse::<ContainerRow>(body);
        for r in rows {
            out.push(self.container(r).await)?;
        }
        Ok(out)
    }

    async fn container(&self, r: ContainerRow) -> Result<ContainerOut, RowError> {
        let ts = timestamp(r.ts)?;
        Ok(ContainerOut {
            ts: format(ts, SECONDS),
            server_id: self.server,
            project_id: self.project(r.ids.service).await?,
            service_id: r.ids.service,
            replica: replica(&r.container),
            cpu_cores: r.cpu_cores,
            mem_used: r.mem_used,
            net_rx: r.net_rx,
            net_tx: r.net_tx,
            disk_read: r.disk_read,
            disk_write: r.disk_write,
        })
    }

    pub async fn logs(&self, body: &[u8]) -> Result<Converted, sqlx::Error> {
        let (rows, mut out) = parse::<LogRow>(body);
        for r in rows {
            out.push(self.log(r).await)?;
        }
        Ok(out)
    }

    async fn log(&self, r: LogRow) -> Result<LogOut, RowError> {
        let ts = timestamp(r.ts)?;
        let (project, deployment) = self.ids(r.ids).await?;
        let message = clip(&r.message, MAX_MESSAGE);
        let stream = match r.stream {
            LogStream::Stdout => "stdout",
            LogStream::Stderr => "stderr",
        };
        let (level, attributes) = level(message, stream);
        Ok(LogOut {
            ts: format(ts, NANOS),
            server_id: self.server,
            project_id: project,
            service_id: r.ids.service,
            deployment_id: deployment,
            replica: replica(&r.container),
            stream: stream.to_owned(),
            level,
            message: message.to_owned(),
            attributes: attributes.unwrap_or_default(),
        })
    }

    pub async fn requests(&self, body: &[u8]) -> Result<Converted, sqlx::Error> {
        let (rows, mut out) = parse::<HttpRow>(body);
        for r in rows {
            out.push(self.request(r).await)?;
        }
        Ok(out)
    }

    async fn request(&self, r: HttpRow) -> Result<HttpOut, RowError> {
        let ts = timestamp(r.ts)?;
        let (project, deployment) = self.ids(r.ids).await?;
        Ok(HttpOut {
            ts: format(ts, MILLIS),
            server_id: self.server,
            project_id: project,
            service_id: r.ids.service,
            deployment_id: deployment,
            replica: replica(&r.container),
            method: clip(&r.method, 16).to_owned(),
            host: clip(&r.host, MAX_SHORT).to_owned(),
            path: clip(&r.path, MAX_PATH).to_owned(),
            query: clip(&r.query, MAX_PATH).to_owned(),
            status: r.status,
            duration_us: r.duration_us,
            rx_bytes: r.rx_bytes,
            tx_bytes: r.tx_bytes,
            client_ip: clip(&r.client_ip, 64).to_owned(),
            country: clip(&r.country, 8).to_owned(),
            user_agent: clip(&r.user_agent, MAX_USER_AGENT).to_owned(),
            proto: clip(&r.proto, 16).to_owned(),
            cf_ray: clip(&r.cf_ray, 64).to_owned(),
            trace: clip(&r.trace, MAX_TRACE).to_owned(),
        })
    }
}

/// A line that isn't a row is skipped like a bad row.
fn parse<T: DeserializeOwned>(body: &[u8]) -> (Vec<T>, Converted) {
    let mut rows = Vec::new();
    let mut out = Converted::default();
    for line in body.split(|b| *b == b'\n') {
        if line.trim_ascii().is_empty() {
            continue;
        }
        match serde_json::from_slice::<T>(line) {
            Ok(row) => rows.push(row),
            Err(_) => out.skipped += 1,
        }
    }
    (rows, out)
}

impl Converted {
    fn push(&mut self, row: Result<impl Serialize, RowError>) -> Result<(), sqlx::Error> {
        match row {
            Ok(row) => {
                // A struct of numbers and strings always serializes.
                if serde_json::to_writer(&mut self.rows, &row).is_ok() {
                    self.rows.push(b'\n');
                }
                Ok(())
            }
            Err(RowError::Bad) => {
                self.skipped += 1;
                Ok(())
            }
            Err(RowError::Store(err)) => Err(err),
        }
    }
}

#[derive(Serialize)]
struct HostOut {
    ts: String,
    server_id: Uuid,
    cpu_cores: f64,
    cores: u32,
    mem_used: u64,
    mem_total: u64,
    load1: f64,
    disk_used: u64,
    net_rx: u64,
    net_tx: u64,
}

#[derive(Serialize)]
struct ContainerOut {
    ts: String,
    server_id: Uuid,
    project_id: Uuid,
    service_id: Uuid,
    replica: String,
    cpu_cores: f64,
    mem_used: u64,
    net_rx: u64,
    net_tx: u64,
    disk_read: u64,
    disk_write: u64,
}

#[derive(Serialize)]
struct LogOut {
    ts: String,
    server_id: Uuid,
    project_id: Uuid,
    service_id: Uuid,
    deployment_id: Uuid,
    replica: String,
    stream: String,
    level: &'static str,
    message: String,
    attributes: Attributes,
}

#[derive(Serialize)]
struct HttpOut {
    ts: String,
    server_id: Uuid,
    project_id: Uuid,
    service_id: Uuid,
    deployment_id: Uuid,
    replica: String,
    method: String,
    host: String,
    path: String,
    query: String,
    status: u16,
    duration_us: u64,
    rx_bytes: u64,
    tx_bytes: u64,
    client_ip: String,
    country: String,
    user_agent: String,
    proto: String,
    cf_ray: String,
    trace: String,
}
