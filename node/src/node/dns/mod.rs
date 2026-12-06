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

mod answer;
mod forward;
mod serve;

use std::collections::{BTreeMap, HashMap};
use std::io;
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use std::sync::Arc;
use uuid::Uuid;

use meridian_proto::node::private_domain;
use meridian_proto::runtime::report;
use tokio::net::{TcpListener, UdpSocket};
use tokio::sync::watch;
use tokio_util::sync::{CancellationToken, DropGuard};

/// Where the resolver listens on the gateway, over UDP and TCP.
const PORT: u16 = 53;
/// Where the host's resolvers are listed: `meridian-node` runs on the
/// host's network, so these are the host's own.
const RESOLV_CONF: &str = "/etc/resolv.conf";
/// Asked when the host lists no resolver.
const FALLBACK_UPSTREAM: IpAddr = IpAddr::V4(Ipv4Addr::new(1, 1, 1, 1));
/// The most of the host's resolvers used, as the C library does.
const MAX_UPSTREAMS: usize = 3;

/// The resolver couldn't start.
#[derive(Debug, thiserror::Error)]
pub enum DnsError {
    #[error("container subnet {0:?} is not an IPv4 network")]
    Subnet(String),
    #[error("listen on {transport} {addr}")]
    Bind {
        transport: &'static str,
        addr: SocketAddr,
        #[source]
        source: io::Error,
    },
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

/// The resolver while it listens; dropping it stops it.
#[derive(Debug)]
struct Running {
    gateway: Ipv4Addr,
    clients: Subnet,
    _stop: DropGuard,
}

/// The node's private DNS, kept across passes.
#[derive(Debug)]
pub struct Dns {
    table: watch::Sender<Arc<Table>>,
    running: Option<Running>,
    shutdown: CancellationToken,
    /// Why the last start failed, so a failure is logged once and not
    /// every pass.
    failing: Option<String>,
}

impl Dns {
    /// A resolver that listens once [`Dns::serve`] is called, until
    /// `shutdown`.
    pub fn new(shutdown: CancellationToken) -> Self {
        Self {
            table: watch::Sender::new(Arc::default()),
            running: None,
            shutdown,
            failing: None,
        }
    }

    /// Makes the resolver listen on `gateway`, port 53, for the clients in
    /// `subnet`, the node's container subnet; listening elsewhere before, it
    /// moves. A failure is logged, once, and tried again on the next call.
    pub async fn serve(&mut self, gateway: Ipv4Addr, subnet: &str) {
        let Some(clients) = Subnet::parse(subnet) else {
            self.failed(&DnsError::Subnet(subnet.to_owned()));
            return;
        };
        if self
            .running
            .as_ref()
            .is_some_and(|running| running.gateway == gateway && running.clients == clients)
        {
            return;
        }
        // The old address goes first: the new one may be the same.
        self.running = None;
        match self.listen(gateway, clients).await {
            Ok(running) => {
                self.running = Some(running);
                self.failing = None;
                tracing::info!("private DNS on {gateway}:{PORT} for {subnet}");
            }
            Err(err) => self.failed(&err),
        }
    }

    /// Stops the resolver, on a server that is no longer a node.
    pub fn stop(&mut self) {
        if self.running.take().is_some() {
            tracing::info!("private DNS stopped");
        }
    }

    /// Gives the resolver the private names to answer, the only ones it
    /// answers, by project: those of this node's units, `local`, with their
    /// copies here, and those Meridian lists, `internal`, by service name,
    /// with the other nodes' copies; the project of each of this node's
    /// services' containers, `callers`, by address; and the host's
    /// resolvers, read again each time.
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
        let gateway = self.running.as_ref().map(|running| running.gateway);
        let table = Table {
            names,
            callers,
            upstreams: upstreams(gateway).await,
        };
        self.table.send_if_modified(|current| {
            if **current == table {
                return false;
            }
            *current = Arc::new(table);
            true
        });
    }

    /// Answers the container at `address`, which a deploy just started for
    /// one of `project`'s services, that project's names from now on. The
    /// next [`Dns::update`] only learns of it once its deploy is done, and
    /// its health check may need those names, such as an API's that pings
    /// its database.
    pub fn admit(&self, address: Ipv4Addr, project: Uuid) {
        self.table.send_if_modified(|current| {
            if current.callers.get(&address) == Some(&project) {
                return false;
            }
            let mut table = Table::clone(current);
            table.callers.insert(address, project);
            *current = Arc::new(table);
            true
        });
    }

    fn failed(&mut self, err: &DnsError) {
        let error = report(err);
        if self.failing.as_ref() != Some(&error) {
            tracing::warn!("private DNS: {error}");
            self.failing = Some(error);
        }
    }

    /// Binds the gateway's port 53 over UDP and TCP and starts answering.
    async fn listen(&self, gateway: Ipv4Addr, clients: Subnet) -> Result<Running, DnsError> {
        let addr = SocketAddr::from((gateway, PORT));
        let udp = UdpSocket::bind(addr)
            .await
            .map_err(|source| DnsError::Bind {
                transport: "udp",
                addr,
                source,
            })?;
        let tcp = TcpListener::bind(addr)
            .await
            .map_err(|source| DnsError::Bind {
                transport: "tcp",
                addr,
                source,
            })?;
        let stop = self.shutdown.child_token();
        tokio::spawn(serve::udp(
            Arc::new(udp),
            clients,
            self.table.subscribe(),
            stop.clone(),
        ));
        tokio::spawn(serve::tcp(
            tcp,
            clients,
            self.table.subscribe(),
            stop.clone(),
        ));
        Ok(Running {
            gateway,
            clients,
            _stop: stop.drop_guard(),
        })
    }
}

/// A name as the table keys it: lowercase, without the root's dot.
fn normalize(name: &str) -> String {
    name.trim_end_matches('.').to_ascii_lowercase()
}

/// The host's resolvers, from [`RESOLV_CONF`], at most [`MAX_UPSTREAMS`]
/// of them and never the resolver's own `gateway`; [`FALLBACK_UPSTREAM`]
/// when it lists none.
async fn upstreams(gateway: Option<Ipv4Addr>) -> Vec<SocketAddr> {
    let conf = tokio::fs::read_to_string(RESOLV_CONF)
        .await
        .unwrap_or_default();
    let mut found: Vec<SocketAddr> = conf
        .lines()
        .filter_map(|line| {
            let mut words = line.split_whitespace();
            (words.next() == Some("nameserver")).then(|| words.next())?
        })
        // A scoped IPv6 address, `fe80::1%eth0`, doesn't parse: skipped.
        .filter_map(|addr| addr.parse::<IpAddr>().ok())
        .filter(|addr| gateway.is_none_or(|gateway| *addr != IpAddr::V4(gateway)))
        .map(|addr| SocketAddr::new(addr, PORT))
        .take(MAX_UPSTREAMS)
        .collect();
    if found.is_empty() {
        found.push(SocketAddr::new(FALLBACK_UPSTREAM, PORT));
    }
    found
}
