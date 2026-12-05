//! The `meridian-proxy` command line. `run` starts the proxy; the other
//! commands talk to a running one over its control socket, for the installer
//! and for people. meridian-node calls the socket itself.

use std::collections::BTreeMap;
use std::fmt;
use std::io::{self, Write as _};
use std::net::{Ipv4Addr, SocketAddr};
use std::path::PathBuf;
use std::time::Duration;

use clap::{Args, Parser, Subcommand};
use http::StatusCode;

use meridian_proto::duration::{format_duration, parse_duration};
use meridian_proto::proxy::DeployRequest;
use meridian_proto::proxy::client::{ControlClient, ControlError};
use meridian_proto::runtime::{VERSION, report};

pub use meridian_proto::proxy::DEFAULT_SOCKET;
pub const DEFAULT_STATE: &str = "/var/lib/meridian-proxy/state.json";

/// How long past `--wait` the CLI waits for the proxy, which enforces the wait
/// itself, before giving up on it.
const WAIT_BACKSTOP: Duration = Duration::from_secs(2);
/// How long the CLI waits for `list` after a deploy timed out.
const LIST_TIMEOUT: Duration = Duration::from_secs(5);

#[derive(Debug, Parser)]
#[command(
    name = "meridian-proxy",
    version = VERSION,
    about = "Meridian's reverse proxy, and the CLI that controls it"
)]
pub struct Cli {
    #[command(subcommand)]
    pub command: Command,
}

#[derive(Debug, Subcommand)]
pub enum Command {
    /// Run the proxy.
    Run(RunArgs),
    /// Health-check a target, then switch a service to it.
    Deploy(DeployArgs),
    /// Stop routing a service, once its requests have drained.
    Remove { service: String },
    /// Print the routed services, one `<name> <target> <hosts>` per line.
    List,
    /// Replace the remote routes, or print them with --list.
    Remote(RemoteArgs),
    /// Print the version.
    Version,
}

#[derive(Debug, Args)]
pub struct RunArgs {
    /// The plain HTTP listener.
    #[arg(long, default_value = ":80", value_parser = listen_addr)]
    pub http: SocketAddr,
    /// The HTTPS listener, served only with a fallback certificate.
    #[arg(long, default_value = ":443", value_parser = listen_addr)]
    pub https: SocketAddr,
    /// The listener for this node's Cloudflare Tunnel connector.
    #[arg(long, default_value = ":8080", value_parser = listen_addr)]
    pub tunnel: SocketAddr,
    /// The listener other nodes forward their remote routes to.
    #[arg(long, default_value = ":8081", value_parser = listen_addr)]
    pub mesh: SocketAddr,
    /// The control socket.
    #[arg(long, default_value = DEFAULT_SOCKET)]
    pub socket: PathBuf,
    /// Where the services are saved; `remote.json` and `peers.json` sit
    /// beside it.
    #[arg(long, default_value = DEFAULT_STATE)]
    pub state: PathBuf,
    /// The certificate served on the HTTPS listener (PEM).
    #[arg(long, requires = "fallback_key")]
    pub fallback_cert: Option<PathBuf>,
    /// The fallback certificate's private key (PEM).
    #[arg(long, requires = "fallback_cert")]
    pub fallback_key: Option<PathBuf>,
    /// The only service the plain HTTP and HTTPS listeners serve; repeat
    /// for more. Every other service is served on the tunnel and mesh
    /// listeners alone, so a proxy whose ports are published, as the
    /// control server's is for Meridian, never serves a site past
    /// Cloudflare. Without it they serve every service.
    #[arg(long = "edge-only", value_name = "SERVICE")]
    pub edge_only: Vec<String>,
}

#[derive(Debug, Args)]
pub struct DeployArgs {
    pub service: String,
    /// The new target, `<host>:<port>`.
    #[arg(long)]
    pub target: String,
    /// A host the service answers; repeat for more.
    #[arg(long = "host", required = true)]
    pub hosts: Vec<String>,
    /// The path the health check requests, for the first host; without one
    /// the target only has to take a connection.
    #[arg(long)]
    pub health_path: Option<String>,
    /// How long the target has to answer healthy [default: 30s]. The node
    /// always sends the service's own health check timeout, so the default
    /// is only for a deploy by hand.
    #[arg(long, value_parser = parse_duration)]
    pub health_timeout: Option<Duration>,
    /// How long the old target has to finish its requests [default: 30s].
    #[arg(long, value_parser = parse_duration)]
    pub drain_timeout: Option<Duration>,
    /// A request header to add to each access-log line; repeat for more.
    #[arg(long = "log-request-header")]
    pub log_request_headers: Vec<String>,
    /// Give up, without switching, if the deploy hasn't been health-checked
    /// within this long, queueing included.
    #[arg(long, value_parser = parse_duration)]
    pub wait: Option<Duration>,
}

#[derive(Debug, Args)]
pub struct RemoteArgs {
    /// Print the routes instead of setting them.
    #[arg(long, conflicts_with = "routes")]
    pub list: bool,
    /// `<host>=<addr>[,<addr>]…`; none clears every route.
    #[arg(value_parser = route)]
    pub routes: Vec<(String, Vec<String>)>,
}

/// A listen address: `:port` for every IPv4 interface, or `ip:port`.
fn listen_addr(value: &str) -> Result<SocketAddr, String> {
    if let Some(port) = value.strip_prefix(':') {
        let port: u16 = port
            .parse()
            .map_err(|_| format!("invalid port in {value:?}"))?;
        return Ok(SocketAddr::from((Ipv4Addr::UNSPECIFIED, port)));
    }
    value
        .parse()
        .map_err(|_| format!("invalid address {value:?}: want :port or ip:port"))
}

/// One remote route, `<host>=<addr>[,<addr>]…`.
fn route(value: &str) -> Result<(String, Vec<String>), String> {
    let (host, addrs) = value
        .split_once('=')
        .filter(|(host, addrs)| !host.is_empty() && !addrs.is_empty())
        .ok_or_else(|| format!("invalid route {value:?}: want <host>=<addr>[,<addr>]…"))?;
    let addrs = addrs
        .split(',')
        .filter(|addr| !addr.is_empty())
        .map(str::to_owned)
        .collect();
    Ok((host.to_owned(), addrs))
}

#[derive(Debug, thiserror::Error)]
pub enum CliError {
    #[error(transparent)]
    Control(#[from] ControlError),
    #[error("deploy {name} timed out after {wait} (--wait){outcome}")]
    TimedOut {
        name: String,
        wait: String,
        outcome: Outcome,
    },
    #[error("write output")]
    Output(#[from] io::Error),
}

/// Which way a deploy went when its `--wait` passed.
#[derive(Debug)]
pub enum Outcome {
    /// The swap happened; the old target was still draining.
    Switched(String),
    NotSwitched(String),
    /// `list` failed too.
    Unknown(String),
}

impl fmt::Display for Outcome {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Switched(target) => write!(f, " while draining; switched to {target}"),
            Self::NotSwitched(target) => write!(f, "; not switched to {target}"),
            Self::Unknown(reason) => write!(f, "; outcome unknown: {reason}"),
        }
    }
}

/// `meridian-proxy deploy`. The proxy enforces `--wait` itself and answers 504 when it
/// passes; the CLI's own bound is only a backstop for a proxy that never
/// answers.
pub async fn deploy(client: &ControlClient, args: DeployArgs) -> Result<(), CliError> {
    let wait = args.wait.filter(|wait| !wait.is_zero());
    let request = DeployRequest {
        target: args.target,
        hosts: args.hosts,
        health_path: args.health_path,
        health_timeout: args.health_timeout.map(format_duration),
        drain_timeout: args.drain_timeout.map(format_duration),
        log_request_headers: args.log_request_headers,
        wait: wait.map(format_duration),
    };
    let Some(wait) = wait else {
        return Ok(client.deploy(&args.service, &request).await?);
    };

    let answer = tokio::time::timeout(
        wait.saturating_add(WAIT_BACKSTOP),
        client.deploy(&args.service, &request),
    )
    .await;
    let outcome = match answer {
        Ok(Ok(())) => return Ok(()),
        Ok(Err(ControlError::Server { status, .. })) if status == StatusCode::GATEWAY_TIMEOUT => {
            Outcome::NotSwitched(request.target)
        }
        Ok(Err(err)) => return Err(err.into()),
        // The wait may pass after the swap, while the old target drains, so
        // look before saying which way it went.
        Err(_) => outcome(client, &args.service, &request.target).await,
    };
    Err(CliError::TimedOut {
        name: args.service,
        wait: format_duration(wait),
        outcome,
    })
}

async fn outcome(client: &ControlClient, name: &str, target: &str) -> Outcome {
    match tokio::time::timeout(LIST_TIMEOUT, client.list()).await {
        Ok(Ok(services))
            if services
                .iter()
                .any(|s| s.name == name && s.target == target) =>
        {
            Outcome::Switched(target.to_owned())
        }
        Ok(Ok(_)) => Outcome::NotSwitched(target.to_owned()),
        Ok(Err(err)) => Outcome::Unknown(report(&err)),
        Err(_) => Outcome::Unknown(format!(
            "list gave no answer within {}",
            format_duration(LIST_TIMEOUT)
        )),
    }
}

/// `meridian-proxy remove`. An unknown service fails with
/// `no service "<service>"`.
pub async fn remove(client: &ControlClient, service: &str) -> Result<(), CliError> {
    Ok(client.remove(service).await?)
}

/// `meridian-proxy list`: `<name>\t<target>\t<host1,host2>` per service, by name.
pub async fn list(client: &ControlClient) -> Result<(), CliError> {
    let services = client.list().await?;
    let mut out = io::stdout().lock();
    for service in services {
        writeln!(
            out,
            "{}\t{}\t{}",
            service.name,
            service.target,
            service.hosts.join(",")
        )?;
    }
    out.flush()?;
    Ok(())
}

/// `meridian-proxy remote`: replaces every route, or with `--list` prints
/// `<host>\t<addr1,addr2>` per host, by host.
pub async fn remote(client: &ControlClient, args: RemoteArgs) -> Result<(), CliError> {
    if !args.list {
        client
            .set_remote(&args.routes.into_iter().collect())
            .await?;
        return Ok(());
    }
    let routes: BTreeMap<_, _> = client.remote().await?.into_iter().collect();
    let mut out = io::stdout().lock();
    for (host, addrs) in routes {
        writeln!(out, "{host}\t{}", addrs.join(","))?;
    }
    out.flush()?;
    Ok(())
}
