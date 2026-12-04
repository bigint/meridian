//! The firewall rules that let containers on different servers reach each
//! other through `wg0` with their own addresses and keep them off the
//! builder's registry, added with the `iptables` binary when missing.
//!
//! The rules that must run before Docker's own sit in chains of Meridian's,
//! each jumped to first from the chain Docker writes to. Docker inserts at
//! the top of those chains whenever it makes a network, so every pass puts
//! the jump back on top when it isn't.

use std::io;
use std::process::{ExitStatus, Stdio};
use std::time::Duration;

use tokio::process::Command;
use tokio_util::sync::CancellationToken;

use crate::mesh::{BUILD_BRIDGE, CONTAINER_RANGE, INTERFACE, SERVER_RANGE};

/// Let containers on one server reach those on another through `wg0`.
/// Docker's own rules would drop forwarded traffic between a bridge and
/// another interface; `DOCKER-USER` runs first.
const CONTAINER_RULES: [[&str; 6]; 3] = [
    ["-s", CONTAINER_RANGE, "-d", CONTAINER_RANGE, "-j", "ACCEPT"],
    ["-i", INTERFACE, "-d", CONTAINER_RANGE, "-j", "ACCEPT"],
    ["-o", INTERFACE, "-s", CONTAINER_RANGE, "-j", "ACCEPT"],
];

/// A chain of Meridian's, jumped to first from Docker's `from` in `table`.
struct Chain {
    table: &'static str,
    from: &'static str,
    name: &'static str,
    rules: &'static [&'static [&'static str]],
}

/// The raw table's rules, matched before Docker's NAT and filter rules see
/// a packet, so on its original destination; and the nat table's, matched
/// before Docker's masquerade.
const CHAINS: [Chain; 2] = [
    Chain {
        table: "raw",
        from: "PREROUTING",
        name: "MERIDIAN-PREROUTING",
        rules: &[
            &MESH_IN_RULE,
            &REGISTRY_RULE,
            &BUILD_TO_SERVERS_RULE,
            &BUILD_TO_CONTAINERS_RULE,
        ],
    },
    Chain {
        table: "nat",
        from: "POSTROUTING",
        name: "MERIDIAN-POSTROUTING",
        rules: &[&KEEP_ADDRESS_RULE],
    },
];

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

/// Keeps builds off the mesh. A build's `RUN` steps run in buildkitd's
/// network, on [`BUILD_BRIDGE`]: they reach the internet for their packages,
/// but no server's mesh address (the registry, a proxy's mesh listener,
/// another server through `wg0`) and no container. Dropped on the packet's
/// original destination, before Docker's NAT sends it to the registry's
/// container. meridian-builder pushes the image from the host, which never
/// passes here.
const BUILD_TO_SERVERS_RULE: [&str; 6] = ["-i", BUILD_BRIDGE, "-d", SERVER_RANGE, "-j", "DROP"];
/// And off every container, on this server or another.
const BUILD_TO_CONTAINERS_RULE: [&str; 6] =
    ["-i", BUILD_BRIDGE, "-d", CONTAINER_RANGE, "-j", "DROP"];

/// Keeps a container's own address on its way to another server's
/// containers. Docker masquerades whatever leaves a bridge, which would give
/// every container's traffic over `wg0` its server's mesh address: a proxy
/// that trusts another node's proxy couldn't tell it from any app beside
/// it. Every node routes the others' container subnets over `wg0`, so the
/// replies find their way back. Accepting ends the nat table for the
/// packet, ahead of Docker's masquerade.
const KEEP_ADDRESS_RULE: [&str; 8] = [
    "-s",
    CONTAINER_RANGE,
    "-d",
    CONTAINER_RANGE,
    "-o",
    INTERFACE,
    "-j",
    "ACCEPT",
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

/// Makes each of Meridian's chains with its rules, jumped to first, and
/// adds each `DOCKER-USER` rule, whatever is missing.
pub(super) async fn ensure_rules(shutdown: &CancellationToken) -> Result<(), FirewallError> {
    for chain in &CHAINS {
        ensure_chain(chain, shutdown).await?;
    }
    new_chain("filter", "DOCKER-USER", shutdown).await?;
    for rule in CONTAINER_RULES {
        let with = |action| [&[action, "DOCKER-USER"], &rule[..]].concat();
        if !present(&with("-C"), shutdown).await? {
            iptables(&with("-I"), shutdown).await?;
        }
    }
    Ok(())
}

/// Makes `chain` unless it is there, adds whichever of its rules is
/// missing, and moves the jump to it to the top of its `from` chain unless
/// it is the first rule there.
async fn ensure_chain(chain: &Chain, shutdown: &CancellationToken) -> Result<(), FirewallError> {
    let Chain {
        table,
        from,
        name,
        rules,
    } = *chain;
    new_chain(table, name, shutdown).await?;
    for rule in rules {
        let with = |action| [&["-t", table, action, name], *rule].concat();
        if !present(&with("-C"), shutdown).await? {
            iptables(&with("-A"), shutdown).await?;
        }
    }
    let listed = iptables(&["-t", table, "-S", from], shutdown).await?;
    let first = listed.lines().find(|line| line.starts_with("-A "));
    if first == Some(format!("-A {from} -j {name}").as_str()) {
        return Ok(());
    }
    let jump = |action| ["-t", table, action, from, "-j", name];
    while present(&jump("-C"), shutdown).await? {
        iptables(&jump("-D"), shutdown).await?;
    }
    iptables(&["-t", table, "-I", from, "1", "-j", name], shutdown).await?;
    Ok(())
}

/// Makes the chain `name` in `table` unless it is there.
async fn new_chain(
    table: &str,
    name: &str,
    shutdown: &CancellationToken,
) -> Result<(), FirewallError> {
    match iptables(&["-t", table, "-N", name], shutdown).await {
        Err(FirewallError::Failed { output, .. }) if output.contains("exists") => Ok(()),
        result => result.map(drop),
    }
}

/// Whether the rule an `iptables -C` call checks is there. Only a check
/// iptables answered with "no such rule" (exit 1) says it isn't: one that
/// timed out, never ran or gave up on the xtables lock (exit 4) says
/// nothing, and inserting then could add the rule twice.
async fn present(check: &[&str], shutdown: &CancellationToken) -> Result<bool, FirewallError> {
    match iptables(check, shutdown).await {
        Ok(_) => Ok(true),
        Err(FirewallError::Failed { status, .. }) if status.code() == Some(1) => Ok(false),
        Err(err) => Err(err),
    }
}

/// Runs `iptables -w 10 <args>`, waiting up to [`LOCK_WAIT`] for the
/// xtables lock, killed after [`CALL_TIMEOUT`] or if meridian-node is
/// shutting down; what it printed.
async fn iptables(args: &[&str], shutdown: &CancellationToken) -> Result<String, FirewallError> {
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
        return Ok(String::from_utf8_lossy(&output.stdout).into_owned());
    }
    let mut text = String::from_utf8_lossy(&output.stdout).into_owned();
    text.push_str(&String::from_utf8_lossy(&output.stderr));
    Err(FirewallError::Failed {
        args: joined(),
        status: output.status,
        output: text.trim().to_owned(),
    })
}
