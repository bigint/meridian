//! The firewall rules that let containers on different servers reach each
//! other through `wg0`, added with the `iptables` binary when missing.

use std::io;
use std::process::{ExitStatus, Stdio};

use tokio::process::Command;
use tokio_util::sync::CancellationToken;

use crate::mesh::{CONTAINER_RANGE, INTERFACE};

/// Let containers on one server reach those on another through `wg0`.
/// Docker's own rules would drop forwarded traffic between a bridge and
/// another interface; `DOCKER-USER` runs first.
const CONTAINER_RULES: [[&str; 6]; 3] = [
    ["-s", CONTAINER_RANGE, "-d", CONTAINER_RANGE, "-j", "ACCEPT"],
    ["-i", INTERFACE, "-d", CONTAINER_RANGE, "-j", "ACCEPT"],
    ["-o", INTERFACE, "-s", CONTAINER_RANGE, "-j", "ACCEPT"],
];

/// Lets the mesh reach containers by their address. Docker 28 and later
/// drop, in the raw table, any packet for a container's address that didn't
/// come in on its bridge, before `DOCKER-USER` sees it; accepting the
/// mesh's packets first ends the raw chain ahead of those drops.
const MESH_IN_CHAIN: &str = "PREROUTING";
const MESH_IN_RULE: [&str; 6] = ["-i", INTERFACE, "-d", CONTAINER_RANGE, "-j", "ACCEPT"];

/// An `iptables` call failed.
#[derive(Debug, thiserror::Error)]
pub enum FirewallError {
    #[error("iptables {args}")]
    Spawn {
        args: String,
        #[source]
        source: io::Error,
    },
    #[error("iptables {args}: {status}: {output}")]
    Failed {
        args: String,
        status: ExitStatus,
        output: String,
    },
    #[error("iptables {args}: stopped by shutdown")]
    Cancelled { args: String },
}

/// Adds the raw rule and each `DOCKER-USER` rule unless it is there.
pub(super) async fn allow_containers(shutdown: &CancellationToken) -> Result<(), FirewallError> {
    let raw = |action: &'static str| {
        let mut args = vec!["-t", "raw", action, MESH_IN_CHAIN];
        if action == "-I" {
            args.push("1");
        }
        args.extend(MESH_IN_RULE);
        args
    };
    if iptables(&raw("-C"), shutdown).await.is_err() {
        iptables(&raw("-I"), shutdown).await?;
    }
    if let Err(err) = iptables(&["-N", "DOCKER-USER"], shutdown).await
        && !matches!(&err, FirewallError::Failed { output, .. } if output.contains("exists"))
    {
        return Err(err);
    }
    for rule in CONTAINER_RULES {
        let with = |action| [&[action, "DOCKER-USER"], &rule[..]].concat();
        if iptables(&with("-C"), shutdown).await.is_ok() {
            continue;
        }
        iptables(&with("-I"), shutdown).await?;
    }
    Ok(())
}

/// Runs `iptables -w <args>`, waiting for the xtables lock as long as it
/// takes, and killed if meridian-node is shutting down.
async fn iptables(args: &[&str], shutdown: &CancellationToken) -> Result<(), FirewallError> {
    let joined = || args.join(" ");
    let output = Command::new("iptables")
        .arg("-w")
        .args(args)
        .stdin(Stdio::null())
        .kill_on_drop(true)
        .output();
    let output = tokio::select! {
        output = output => output.map_err(|source| FirewallError::Spawn { args: joined(), source })?,
        () = shutdown.cancelled() => return Err(FirewallError::Cancelled { args: joined() }),
    };
    if output.status.success() {
        return Ok(());
    }
    let mut text = String::from_utf8_lossy(&output.stdout).into_owned();
    text.push_str(&String::from_utf8_lossy(&output.stderr));
    Err(FirewallError::Failed {
        args: joined(),
        status: output.status,
        output: text.trim().to_owned(),
    })
}
