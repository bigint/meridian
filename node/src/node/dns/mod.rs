//! The node's private DNS: a resolver on the `meridian` network's gateway,
//! the bridge's own address on the host, which every unit's container is
//! made with as its DNS server. Docker's own resolver in a container
//! answers the names of containers on the network and sends every other
//! name here, from the container's own address.
//!
//! A service's private name, `<service>.meridian.internal`, is answered
//! here, from the asking container's own project only: the copies of the
//! service of that name in it, as one of this node's own units or one
//! Meridian lists, with this node's own copy first when it runs one, then
//! the copies on other nodes. Any other name in that zone, and any asked by
//! a container that is no service's, has no such name. Every other name,
//! another `.internal` one such as a cloud's metadata server's too, is
//! passed to the host's resolvers and their answer relayed as it is; when
//! none answers in time, or the resolver has no room for the query, the
//! client is told it failed at once. Only this node's containers are
//! answered, and only on the gateway, so the outside never reaches it.
//!
//! The resolver, `meridian-node dns`, runs in a container of its own on the
//! host's network, `meridian-dns`, so it answers while meridian-node restarts or
//! upgrades. meridian-node writes what it answers to a file in [`DIR`],
//! which the container mounts and the resolver reads again whenever it
//! changes, and replaces the container with one from its own image when
//! it upgrades: the new one listens beside the old one, both with
//! `SO_REUSEPORT`, and the old one stops once the new one does.

mod answer;
mod container;
mod forward;
mod serve;
mod server;

use std::collections::{BTreeMap, HashMap};
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use std::path::{Path, PathBuf};
use uuid::Uuid;

use meridian_proto::fs::write_atomic;
use meridian_proto::node::private_domain;
use meridian_proto::runtime::report;
use serde::{Deserialize, Serialize};
use tokio::sync::Mutex;
use tokio_util::sync::CancellationToken;

use super::docker::Engine;

pub use self::server::run;

/// Where the resolver listens on the gateway, over UDP and TCP.
const PORT: u16 = 53;
/// The directory, beside meridian-node's state, that holds [`TABLE`] and
/// the resolvers' marks that they listen; the resolver's container mounts
/// it at the same path.
pub const DIR: &str = "/var/lib/meridian-node/dns";
/// What the resolver answers, as meridian-node last wrote it: [`Wanted`],
/// in JSON.
const TABLE: &str = "table.json";
/// The environment variable meridian-node gives each resolver it makes a
/// fresh id in: once it listens, the resolver marks it so in [`DIR`],
/// [`ready_path`].
const INSTANCE_ENV: &str = "MERIDIAN_DNS_INSTANCE";

fn table_path() -> PathBuf {
    Path::new(DIR).join(TABLE)
}

/// The mark the resolver made with `instance` leaves once it listens.
fn ready_path(instance: &str) -> PathBuf {
    Path::new(DIR).join(format!("{instance}.ready"))
}

/// What meridian-node wants the resolver to answer, and where: written
/// whole each time it changes.
#[derive(Debug, Default, Clone, PartialEq, Eq, Serialize, Deserialize)]
struct Wanted {
    /// The units' network's gateway, where it listens; none on a server
    /// that runs no units, where it doesn't.
    gateway: Option<Ipv4Addr>,
    /// The node's container subnet, whose clients alone it answers.
    subnet: Option<String>,
    /// Each private name this node knows, by project, lowercase and without
    /// the root's dot, and its addresses: this node's own copy first; none
    /// when no copy is up.
    names: HashMap<Uuid, HashMap<String, Vec<Ipv4Addr>>>,
    /// The project of each of this node's services' containers, by
    /// address: the one whose names it is answered.
    callers: HashMap<Ipv4Addr, Uuid>,
}

/// The node's side of the private DNS, kept across passes: what it wants
/// answered, written to [`TABLE`], and the resolver's container.
#[derive(Debug)]
pub struct Dns {
    /// meridian-node's own image, which the resolver runs.
    image: String,
    /// What was last written, and its bytes; one write at a time.
    wanted: Mutex<(Wanted, Vec<u8>)>,
    shutdown: CancellationToken,
    /// Why the last attempt to keep the resolver running failed, so a
    /// failure is logged once and not every pass.
    failing: Option<String>,
}

impl Dns {
    /// The node's side of a resolver run from `image`, meridian-node's own.
    /// It starts from what was last written, which a resolver that outlived
    /// meridian-node's restart answers: it is written again only once it
    /// changes, so the resolver never goes without its names meanwhile.
    pub fn new(image: String, shutdown: CancellationToken) -> Self {
        let saved = std::fs::read(table_path()).unwrap_or_default();
        let wanted = serde_json::from_slice(&saved).unwrap_or_default();
        Self {
            image,
            wanted: Mutex::new((wanted, saved)),
            shutdown,
            failing: None,
        }
    }

    /// Makes the resolver listen on `gateway`, port 53, for the clients in
    /// `subnet`, the node's container subnet, and keeps its container
    /// running; listening elsewhere before, it moves. A failure is logged,
    /// once, and tried again on the next call.
    pub async fn serve(&mut self, engine: &Engine, gateway: Ipv4Addr, subnet: &str) {
        let written = self
            .change(|wanted| {
                wanted.gateway = Some(gateway);
                wanted.subnet = Some(subnet.to_owned());
            })
            .await;
        let kept = match written {
            Ok(()) => container::keep(engine, &self.image, &self.shutdown).await,
            Err(err) => Err(err),
        };
        match kept {
            Ok(()) => self.failing = None,
            Err(err) => self.failed(&err),
        }
    }

    /// Replaces the resolver's container with one from meridian-node's own
    /// image, when it runs another: the new one listens beside it first.
    /// A failure is only logged: the old one goes on answering.
    pub async fn upgrade(&self, engine: &Engine) {
        if let Err(err) = container::upgrade(engine, &self.image, &self.shutdown).await {
            tracing::warn!("private DNS: {}", report(&err));
        }
    }

    /// Removes the resolver, on a server that is no longer a node.
    pub async fn stop(&mut self, engine: &Engine) {
        match container::remove(engine).await {
            Ok(true) => tracing::info!("private DNS stopped"),
            Ok(false) => {}
            Err(err) => self.failed(&err),
        }
    }

    /// Gives the resolver the private names to answer, the only ones it
    /// answers, by project: those of this node's units, `local`, with their
    /// copies here, and those Meridian lists, `internal`, by service name,
    /// with the other nodes' copies; and the project of each of this node's
    /// services' containers, `callers`, by address. A failure is logged.
    pub async fn update(
        &self,
        local: &BTreeMap<Uuid, BTreeMap<String, Vec<Ipv4Addr>>>,
        internal: &BTreeMap<Uuid, BTreeMap<String, Vec<IpAddr>>>,
        callers: HashMap<Ipv4Addr, Uuid>,
    ) {
        let mut names: HashMap<Uuid, HashMap<String, Vec<Ipv4Addr>>> = HashMap::new();
        let here = local.iter().flat_map(|(&project, services)| {
            services
                .iter()
                .map(move |(name, addrs)| (project, normalize(name), addrs.clone()))
        });
        let others = internal.iter().flat_map(|(&project, services)| {
            services.iter().map(move |(service, addrs)| {
                let addrs: Vec<Ipv4Addr> = addrs
                    .iter()
                    .filter_map(|addr| match addr {
                        IpAddr::V4(addr) => Some(*addr),
                        IpAddr::V6(_) => None,
                    })
                    .collect();
                (project, normalize(&private_domain(service)), addrs)
            })
        });
        for (project, name, addrs) in here.chain(others) {
            let entry = names.entry(project).or_default().entry(name).or_default();
            for addr in addrs {
                if !entry.contains(&addr) {
                    entry.push(addr);
                }
            }
        }
        let written = self
            .change(|wanted| {
                wanted.names = names;
                wanted.callers = callers;
            })
            .await;
        if let Err(err) = written {
            tracing::warn!("private DNS: {}", report(&err));
        }
    }

    /// Answers the container at `address`, which a deploy just started for
    /// one of `project`'s services, that project's names from now on. The
    /// next [`Dns::update`] only learns of it once its deploy is done, and
    /// its health check may need those names, such as an API's that pings
    /// its database.
    pub async fn admit(&self, address: Ipv4Addr, project: Uuid) {
        let written = self
            .change(|wanted| {
                wanted.callers.insert(address, project);
            })
            .await;
        if let Err(err) = written {
            tracing::warn!("private DNS: {}", report(&err));
        }
    }

    /// Applies `change` to what the resolver answers, and writes it to
    /// [`TABLE`] when that changed it.
    async fn change(&self, change: impl FnOnce(&mut Wanted)) -> Result<(), DnsError> {
        let mut guard = self.wanted.lock().await;
        let (wanted, saved) = &mut *guard;
        let mut next = wanted.clone();
        change(&mut next);
        let data = serde_json::to_vec(&next).map_err(DnsError::Encode)?;
        if data == *saved {
            return Ok(());
        }
        let written = data.clone();
        tokio::task::spawn_blocking(move || write_atomic(&table_path(), &written))
            .await
            .map_err(|err| DnsError::Write(err.into()))?
            .map_err(DnsError::Write)?;
        *wanted = next;
        *saved = data;
        Ok(())
    }

    fn failed(&mut self, err: &DnsError) {
        let error = report(err);
        if self.failing.as_ref() != Some(&error) {
            tracing::warn!("private DNS: {error}");
            self.failing = Some(error);
        }
    }
}

/// The private DNS failed.
#[derive(Debug, thiserror::Error)]
pub enum DnsError {
    #[error(transparent)]
    Docker(#[from] super::docker::DockerError),
    #[error("encode {TABLE}")]
    Encode(#[source] serde_json::Error),
    #[error("write {TABLE}")]
    Write(#[source] std::io::Error),
    #[error("the new resolver didn't listen within {} seconds", container::READY_TIMEOUT.as_secs())]
    NotReady,
    #[error("interrupted")]
    Cancelled,
}

/// An IPv4 network: the clients the resolver answers.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
struct Subnet {
    network: u32,
    mask: u32,
}

impl Subnet {
    /// `a.b.c.d/len`.
    fn parse(subnet: &str) -> Option<Self> {
        let (network, len) = subnet.split_once('/')?;
        let network: Ipv4Addr = network.parse().ok()?;
        let len: u32 = len.parse().ok()?;
        let mask = u32::MAX.checked_shl(32_u32.checked_sub(len)?).unwrap_or(0);
        Some(Self {
            network: network.to_bits() & mask,
            mask,
        })
    }

    /// Whether `ip` is in it.
    fn contains(self, ip: IpAddr) -> bool {
        match ip {
            IpAddr::V4(ip) => ip.to_bits() & self.mask == self.network,
            IpAddr::V6(ip) => ip
                .to_ipv4_mapped()
                .is_some_and(|ip| self.contains(IpAddr::V4(ip))),
        }
    }
}

/// What the resolver answers with, swapped whole as it changes.
#[derive(Debug, Default, Clone, PartialEq, Eq)]
struct Table {
    /// Each private name this node knows, by project, lowercase and without
    /// the root's dot, and its addresses: this node's own copy first; none
    /// when no copy is up.
    names: HashMap<Uuid, HashMap<String, Vec<Ipv4Addr>>>,
    /// The project of each of this node's services' containers, by
    /// address: the one whose names it is answered.
    callers: HashMap<Ipv4Addr, Uuid>,
    /// The host's resolvers, which every other name goes to, in order.
    upstreams: Vec<SocketAddr>,
}

/// A name as the table keys it: lowercase, without the root's dot.
fn normalize(name: &str) -> String {
    name.trim_end_matches('.').to_ascii_lowercase()
}
