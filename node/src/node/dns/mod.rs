// The resolver runs in its own container with `SO_REUSEPORT`, so it answers while meridian-node restarts.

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

use crate::docker::Engine;

pub use self::server::run;

const PORT: u16 = 53;
pub const DIR: &str = "/var/lib/meridian-node/dns";
const TABLE: &str = "table.json";
const INSTANCE_ENV: &str = "MERIDIAN_DNS_INSTANCE";

fn table_path() -> PathBuf {
    Path::new(DIR).join(TABLE)
}

fn ready_path(instance: &str) -> PathBuf {
    Path::new(DIR).join(format!("{instance}.ready"))
}

#[derive(Debug, Default, Clone, PartialEq, Eq, Serialize, Deserialize)]
struct Wanted {
    gateway: Option<Ipv4Addr>,
    subnet: Option<String>,
    // Lowercase, without the root's dot; this node's own copy first.
    names: HashMap<Uuid, HashMap<String, Vec<Ipv4Addr>>>,
    callers: HashMap<Ipv4Addr, Uuid>,
}

#[derive(Debug)]
pub struct Dns {
    image: String,
    wanted: Mutex<(Wanted, Vec<u8>)>,
    shutdown: CancellationToken,
    failing: Option<String>,
}

impl Dns {
    // Starts from what was last written, so a resolver that outlived a restart keeps its names.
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

    pub async fn upgrade(&self, engine: &Engine) {
        if let Err(err) = container::upgrade(engine, &self.image, &self.shutdown).await {
            tracing::warn!("private DNS: {}", report(&err));
        }
    }

    pub async fn stop(&mut self, engine: &Engine) {
        match container::remove(engine).await {
            Ok(true) => tracing::info!("private DNS stopped"),
            Ok(false) => {}
            Err(err) => self.failed(&err),
        }
    }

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

    // Ahead of the next update, so the deploy's health check can resolve its project's names.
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

#[derive(Debug, thiserror::Error)]
pub enum DnsError {
    #[error(transparent)]
    Docker(#[from] crate::docker::DockerError),
    #[error("encode {TABLE}")]
    Encode(#[source] serde_json::Error),
    #[error("write {TABLE}")]
    Write(#[source] std::io::Error),
    #[error("the new resolver didn't listen within {} seconds", container::READY_TIMEOUT.as_secs())]
    NotReady,
    #[error("interrupted")]
    Cancelled,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
struct Subnet {
    network: u32,
    mask: u32,
}

impl Subnet {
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

    fn contains(self, ip: IpAddr) -> bool {
        match ip {
            IpAddr::V4(ip) => ip.to_bits() & self.mask == self.network,
            IpAddr::V6(ip) => ip
                .to_ipv4_mapped()
                .is_some_and(|ip| self.contains(IpAddr::V4(ip))),
        }
    }
}

#[derive(Debug, Default, Clone, PartialEq, Eq)]
struct Table {
    names: HashMap<Uuid, HashMap<String, Vec<Ipv4Addr>>>,
    callers: HashMap<Ipv4Addr, Uuid>,
    upstreams: Vec<SocketAddr>,
}

fn normalize(name: &str) -> String {
    name.trim_end_matches('.').to_ascii_lowercase()
}
