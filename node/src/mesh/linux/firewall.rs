//! The firewall rules that let containers on different servers reach each
//! other through `wg0` with their own addresses and keep them off the
//! builder's registry, added with the `iptables` binary when missing.

use std::io;
use std::process::{ExitStatus, Stdio};
use std::time::Duration;

use tokio::process::Command;
use tokio_util::sync::CancellationToken;

use crate::mesh::{CONTAINER_RANGE, INTERFACE, SERVER_RANGE};

/// Let containers on one server reach those on another through `wg0`.
/// Docker's own rules would drop forwarded traffic between a bridge and
/// another interface; `DOCKER-USER` runs first.
const CONTAINER_RULES: [[&str; 6]; 3] = [
    ["-s", CONTAINER_RANGE, "-d", CONTAINER_RANGE, "-j", "ACCEPT"],
    ["-i", INTERFACE, "-d", CONTAINER_RANGE, "-j", "ACCEPT"],
    ["-o", INTERFACE, "-s", CONTAINER_RANGE, "-j", "ACCEPT"],
];

/// The raw table's rules, matched before Docker's NAT and filter rules see
/// a packet, so on its original destination.
const RAW_CHAIN: &str = "PREROUTING";
const RAW_RULES: [&[&str]; 2] = [&MESH_IN_RULE, &REGISTRY_RULE];

/// Lets the mesh reach containers by their address. Docker 28 and later
/// drop, in the raw table, any packet for a container's address that didn't
/// come in on its bridge, before `DOCKER-USER` sees it; accepting the
/// mesh's packets first ends the raw chain ahead of those drops.
const MESH_IN_RULE: [&str; 6] = ["-i", INTERFACE, "-d", CONTAINER_RANGE, "-j", "ACCEPT"];

/// Keeps containers off the builder's registry, which has no auth and holds
/// every service's image: it listens on the builder's mesh address, port
/// 5000. Dropped as the packet leaves the container, whichever server it
/// is on, before Docker's NAT sends it to the registry's container or
/// `wg0`'s masquerade gives it the server's own address. Image pulls come
/// from dockerd on the host and never pass here.
const REGISTRY_RULE: [&str; 10] = [
    "-s",
    CONTAINER_RANGE,
    "-d",
    SERVER_RANGE,
    "-p",
    "tcp",
    "--dport",
    "5000",
    "-j",
    "DROP",
];

/// Keeps a container's own address on its way to another server's
/// containers. Docker masquerades whatever leaves a bridge, which would give
/// every container's traffic over `wg0` its server's mesh address: a proxy
/// that trusts another node's proxy couldn't tell it from any app beside
/// it. Every node routes the others' container subnets over `wg0`, so the
/// replies find their way back. Matched first in the nat table's
/// `POSTROUTING`, ahead of Docker's masquerade.
const NAT_CHAIN: &str = "POSTROUTING";
const NO_MASQUERADE_RULE: [&str; 8] = [
    "-s",
    CONTAINER_RANGE,
    "-d",
    CONTAINER_RANGE,
    "-o",
    INTERFACE,
    "-j",
    "RETURN",
];

/// How long, in seconds, `iptables` waits for the xtables lock another
/// process holds before it gives up.
const LOCK_WAIT: &str = "10";
/// How long one `iptables` call may take in all, lock wait included: one
/// that hangs mustn't hold up the pass.
const CALL_TIMEOUT: Duration = Duration::from_secs(30);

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
    #[error("iptables {args}: no answer within {}s", CALL_TIMEOUT.as_secs())]
    TimedOut { args: String },
    #[error("iptables {args}: stopped by shutdown")]
    Cancelled { args: String },
}

/// Adds each raw and nat rule and each `DOCKER-USER` rule unless it is
/// there.
pub(super) async fn ensure_rules(shutdown: &CancellationToken) -> Result<(), FirewallError> {
    let first = RAW_RULES
        .into_iter()
        .map(|rule| ("raw", RAW_CHAIN, rule))
        .chain([("nat", NAT_CHAIN, &NO_MASQUERADE_RULE[..])]);
    for (table, chain, rule) in first {
        let at = |action: &'static str| {
            let mut args = vec!["-t", table, action, chain];
            if action == "-I" {
                args.push("1");
            }
            args.extend(rule);
            args
        };
        if !present(&at("-C"), shutdown).await? {
            iptables(&at("-I"), shutdown).await?;
        }
    }
    if let Err(err) = iptables(&["-N", "DOCKER-USER"], shutdown).await
        && !matches!(&err, FirewallError::Failed { output, .. } if output.contains("exists"))
    {
        return Err(err);
    }
    for rule in CONTAINER_RULES {
        let with = |action| [&[action, "DOCKER-USER"], &rule[..]].concat();
        if !present(&with("-C"), shutdown).await? {
            iptables(&with("-I"), shutdown).await?;
        }
    }
    Ok(())
}

/// Whether the rule an `iptables -C` call checks is there. Only a check
/// iptables answered with "no such rule" (exit 1) says it isn't: one that
/// timed out, never ran or gave up on the xtables lock (exit 4) says
/// nothing, and inserting then could add the rule twice.
async fn present(check: &[&str], shutdown: &CancellationToken) -> Result<bool, FirewallError> {
    match iptables(check, shutdown).await {
        Ok(()) => Ok(true),
        Err(FirewallError::Failed { status, .. }) if status.code() == Some(1) => Ok(false),
        Err(err) => Err(err),
    }
}

/// Runs `iptables -w 10 <args>`, waiting up to [`LOCK_WAIT`] for the
/// xtables lock, killed after [`CALL_TIMEOUT`] or if meridian-node is
/// shutting down.
async fn iptables(args: &[&str], shutdown: &CancellationToken) -> Result<(), FirewallError> {
    let joined = || args.join(" ");
    let output = Command::new("iptables")
        .args(["-w", LOCK_WAIT])
        .args(args)
        .stdin(Stdio::null())
        .kill_on_drop(true)
        .output();
    let output = tokio::select! {
        output = tokio::time::timeout(CALL_TIMEOUT, output) => output
            .map_err(|_| FirewallError::TimedOut { args: joined() })?
            .map_err(|source| FirewallError::Spawn { args: joined(), source })?,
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
