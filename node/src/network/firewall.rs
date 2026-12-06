//! The firewall rules that let containers on different nodes reach each
//! other over the tailnet with their own addresses, keep them off the
//! servers themselves (every tailnet address and the bridges' gateways),
//! keep builds off the tailnet, the LAN and the builder, and let containers
//! ask the node's private DNS past a host firewall such as ufw, added with
//! the `iptables` binary when missing.
//!
//! The rules, which must run before Docker's own, or ufw's, sit in chains
//! of Meridian's, each jumped to first from the chain the others write to.
//! Docker inserts at the top of those chains whenever it makes a network,
//! and Tailscale whenever it starts (its own chains accept whatever comes
//! in on `tailscale0`), so every pass puts the jump back on top when it
//! isn't.

use std::io;
use std::process::{ExitStatus, Stdio};
use std::time::Duration;

use tokio::process::Command;
use tokio_util::sync::CancellationToken;

use super::{BUILD_BRIDGE, CONTAINER_RANGE, INTERFACE, TAILNET_RANGE};

/// Let containers on one node reach those on another through `tailscale0`.
/// Docker's own rules would drop forwarded traffic between a bridge and
/// another interface; `DOCKER-USER` runs first.
const CONTAINER_RULES: [[&str; 6]; 3] = [
    ["-s", CONTAINER_RANGE, "-d", CONTAINER_RANGE, "-j", "ACCEPT"],
    ["-d", CONTAINER_RANGE, "-i", INTERFACE, "-j", "ACCEPT"],
    ["-s", CONTAINER_RANGE, "-o", INTERFACE, "-j", "ACCEPT"],
];

/// A chain of Meridian's, jumped to first from `from` in `table`, holding
/// `rules` in this order and nothing else. Order matters: the first rule a
/// packet matches decides it. Each rule is written as `iptables -S` lists
/// it, its matches in iptables' own order and spelling, so the listing can
/// be checked against them line for line.
struct Chain<'a> {
    table: &'static str,
    from: &'static str,
    name: &'static str,
    rules: Vec<Vec<&'a str>>,
}

/// Meridian's chains: the raw table's, matched before conntrack and
/// Docker's NAT and filter rules see a packet, so on its original
/// destination; the mangle table's, matched once conntrack knows the
/// packet's connection but still on its original destination; the nat
/// table's, matched before Docker's masquerade; the filter table's for
/// what is forwarded, matched before Docker's own in `DOCKER-USER`, which
/// keeps Docker's rules there as they are; and the filter table's for what
/// comes to the host itself, matched before ufw's, which let in the private
/// DNS from `dns_bridge` when it serves one.
fn chains(dns_bridge: Option<&str>) -> [Chain<'_>; 5] {
    let rules = |rules: &[&[&'static str]]| -> Vec<Vec<&'static str>> {
        rules.iter().map(|rule| rule.to_vec()).collect()
    };
    let mut input = rules(&[&BUILD_TO_HOST_RULE, &TAILNET_TO_GATEWAY_RULE]);
    if let Some(bridge) = dns_bridge {
        input.extend(["udp", "tcp"].map(|protocol| dns_rule(bridge, protocol)));
    }
    [
        Chain {
            table: "raw",
            from: "PREROUTING",
            name: "MERIDIAN-PREROUTING",
            rules: rules(&[
                &TAILNET_IN_RULE,
                &BUILD_TO_PRIVATE_RULES[0],
                &BUILD_TO_PRIVATE_RULES[1],
                &BUILD_TO_PRIVATE_RULES[2],
                &BUILD_TO_PRIVATE_RULES[3],
                &BUILD_TO_PRIVATE_RULES[4],
            ]),
        },
        Chain {
            table: "mangle",
            from: "PREROUTING",
            name: "MERIDIAN-PREROUTING",
            rules: rules(&[&CONTAINERS_TO_SERVERS_RULE]),
        },
        Chain {
            table: "nat",
            from: "POSTROUTING",
            name: "MERIDIAN-POSTROUTING",
            rules: rules(&[&KEEP_ADDRESS_RULE]),
        },
        Chain {
            table: "filter",
            from: "DOCKER-USER",
            name: "MERIDIAN-FORWARD",
            rules: rules(&[
                &CONTAINER_RULES[0],
                &CONTAINER_RULES[1],
                &CONTAINER_RULES[2],
            ]),
        },
        Chain {
            table: "filter",
            from: "INPUT",
            name: "MERIDIAN-INPUT",
            rules: input,
        },
    ]
}

/// Lets the tailnet reach containers by their address. Docker 28 and later
/// drop, in the raw table, any packet for a container's address that didn't
/// come in on its bridge, before `DOCKER-USER` sees it; accepting the
/// tailnet's packets first ends the raw chain ahead of those drops.
/// Tailscale lets in only what comes from the node that routes the
/// source's subnet, so another node's container can't be forged from
/// elsewhere on the tailnet.
const TAILNET_IN_RULE: [&str; 6] = ["-d", CONTAINER_RANGE, "-i", INTERFACE, "-j", "ACCEPT"];

/// Keeps builds off every private address. A build's `RUN` steps run in
/// buildkitd's network, on [`BUILD_BRIDGE`], with whatever code the
/// repository pulls in: they reach the internet for their packages, but no
/// server's tailnet address (the registry, another server), no container,
/// and nothing on the builder's own network: the hypervisor, the router,
/// the other machines beside it. Shared (CGNAT) addresses, the tailnet's
/// among them, and link-local ones go too, for a provider's network and a
/// cloud's metadata server. Dropped on the packet's original
/// destination, before Docker's NAT sends it to the registry's container.
/// meridian-builder pushes the image from the host, which never passes
/// here, and buildkitd asks public resolvers, never the LAN's.
const BUILD_TO_PRIVATE_RULES: [[&str; 6]; 5] = [
    ["-d", "10.0.0.0/8", "-i", BUILD_BRIDGE, "-j", "DROP"],
    ["-d", "172.16.0.0/12", "-i", BUILD_BRIDGE, "-j", "DROP"],
    ["-d", "192.168.0.0/16", "-i", BUILD_BRIDGE, "-j", "DROP"],
    ["-d", "100.64.0.0/10", "-i", BUILD_BRIDGE, "-j", "DROP"],
    ["-d", "169.254.0.0/16", "-i", BUILD_BRIDGE, "-j", "DROP"],
];

/// And off the builder itself, on any of its addresses, its public one and
/// its bridge's gateway too: nothing listening on the host is a build's
/// business.
const BUILD_TO_HOST_RULE: [&str; 4] = ["-i", BUILD_BRIDGE, "-j", "DROP"];

/// Keeps the tailnet off this host's container address, the `meridian`
/// bridge's gateway, which is in this node's subnet route. Without this,
/// any device on the tailnet, a container on another node among them, would
/// reach whatever this host listens on (sshd and the like) at the gateway:
/// [`CONTAINERS_TO_SERVERS_RULE`] covers only the tailnet's own addresses.
/// Nothing from the tailnet needs the gateway: the private DNS answers only
/// this node's containers, and a proxy's peer listener is a container's
/// address, forwarded, never the host's. Only what the tailnet starts is
/// dropped, though what this host sends to another node's containers leaves
/// from its tailnet address, so their replies don't come here anyway.
const TAILNET_TO_GATEWAY_RULE: [&str; 11] = [
    "-d",
    CONTAINER_RANGE,
    "-i",
    INTERFACE,
    "-m",
    "conntrack",
    "!",
    "--ctstate",
    "RELATED,ESTABLISHED",
    "-j",
    "DROP",
];

/// Lets this node's containers ask its private DNS over `protocol`, on the
/// gateway of the units' network, whose bridge is `bridge`, port 53
/// (`crate::node::dns`): every unit's only resolver. A host firewall such
/// as ufw drops whatever comes to the host unasked, and Docker's rules let
/// only forwarded traffic past it. The only container address on the host
/// is that gateway, and other nodes' containers aren't the resolver's to
/// answer. Matched by the bridge the packet came in on, as Docker has it
/// for the network, not by its source: anything on the LAN can forge a
/// container's address.
fn dns_rule<'a>(bridge: &'a str, protocol: &'static str) -> Vec<&'a str> {
    vec![
        "-d",
        CONTAINER_RANGE,
        "-i",
        bridge,
        "-p",
        protocol,
        "-m",
        protocol,
        "--dport",
        "53",
        "-j",
        "ACCEPT",
    ]
}

/// Keeps containers off every tailnet address: the builder's registry (no
/// auth, every service's image), every host's own daemons (sshd and the
/// like), the home servers' among them, and every other device on the
/// tailnet. Nothing a container needs listens there: its peers on other
/// nodes are other containers, at their own addresses, and image pulls come
/// from dockerd on the host. Only what a container starts is dropped; its
/// replies to a connection a server opened into it, masqueraded as that
/// server's tailnet address (the control node's proxy on Meridian's own
/// network), go back. Dropped as the packet leaves the container, before
/// Docker's masquerade gives it the server's own address, after which no
/// server could tell it from the host's own.
const CONTAINERS_TO_SERVERS_RULE: [&str; 11] = [
    "-s",
    CONTAINER_RANGE,
    "-d",
    TAILNET_RANGE,
    "-m",
    "conntrack",
    "!",
    "--ctstate",
    "RELATED,ESTABLISHED",
    "-j",
    "DROP",
];

/// Keeps a container's own address on its way to another node's
/// containers. Docker masquerades whatever leaves a bridge, which would give
/// every container's traffic over `tailscale0` its server's tailnet
/// address: a proxy that trusts another node's proxy couldn't tell it from
/// any app beside it. Every node accepts the others' subnet routes, so the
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

/// Makes each of Meridian's chains with its rules, jumped to first,
/// whatever is missing or out of order, with the private DNS let in from
/// `dns_bridge` when it serves one. `DOCKER-USER` is made first when Docker
/// hasn't made it yet: Docker keeps one that is there.
pub(super) async fn ensure_rules(
    dns_bridge: Option<&str>,
    shutdown: &CancellationToken,
) -> Result<(), FirewallError> {
    new_chain("filter", "DOCKER-USER", shutdown).await?;
    for chain in &chains(dns_bridge) {
        ensure_chain(chain, shutdown).await?;
    }
    Ok(())
}

/// Makes `chain` unless it is there, fills it again unless it holds just
/// its rules in order, and moves the jump to it to the top of its `from`
/// chain unless it is the first rule there.
async fn ensure_chain(
    chain: &Chain<'_>,
    shutdown: &CancellationToken,
) -> Result<(), FirewallError> {
    let Chain {
        table,
        from,
        name,
        ref rules,
    } = *chain;
    new_chain(table, name, shutdown).await?;
    if !holds_just(chain, shutdown).await? {
        // The chain is Meridian's alone: emptied and filled in order, which
        // also drops the rules an older meridian-node added and this one
        // no longer has.
        iptables(&["-t", table, "-F", name], shutdown).await?;
        for rule in rules {
            iptables(&[&["-t", table, "-A", name], &rule[..]].concat(), shutdown).await?;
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

/// Whether `chain` holds its rules in their order and no other: its
/// listing is theirs, line for line.
async fn holds_just(
    chain: &Chain<'_>,
    shutdown: &CancellationToken,
) -> Result<bool, FirewallError> {
    let listed = iptables(&["-t", chain.table, "-S", chain.name], shutdown).await?;
    let have = listed.lines().filter(|line| line.starts_with("-A "));
    let want = chain
        .rules
        .iter()
        .map(|rule| format!("-A {} {}", chain.name, rule.join(" ")));
    Ok(have.eq(want))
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
