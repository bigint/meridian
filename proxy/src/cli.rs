//! The `meridian-proxy` command line. `run` starts the proxy; `list` asks a
//! running one over its control socket, for the image's health check.
//! meridian-node calls the socket itself. `hold` only waits: meridian-node
//! runs it in the container that holds the proxy's network, which every
//! proxy it makes joins.

use std::io::{self, Write as _};
use std::path::PathBuf;

use anyhow::Context as _;
use clap::{Parser, Subcommand};

use meridian_proto::proxy::SOCKET;
use meridian_proto::proxy::client::ControlClient;
use meridian_proto::runtime::version;

#[derive(Debug, Parser)]
#[command(
    name = "meridian-proxy",
    version = version(),
    about = "Meridian's reverse proxy"
)]
pub struct Cli {
    #[command(subcommand)]
    pub command: Command,
}

#[derive(Debug, Subcommand)]
pub enum Command {
    /// Run the proxy.
    Run,
    /// Hold the proxy's network for the proxies that join it, until a
    /// signal.
    Hold,
    /// Print the routed services, one `<name> <target> <hosts>` per line.
    List,
    /// Print the version.
    Version,
}

/// `meridian-proxy list`: `<name>\t<target>\t<host1,host2>` per service, by name.
pub async fn list() -> anyhow::Result<()> {
    let services = ControlClient::new(PathBuf::from(SOCKET)).list().await?;
    let mut out = io::stdout().lock();
    for service in services {
        writeln!(
            out,
            "{}\t{}\t{}",
            service.name,
            service.target,
            service.hosts.join(",")
        )
        .context("write output")?;
    }
    out.flush().context("write output")?;
    Ok(())
}
