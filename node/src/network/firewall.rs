// Docker inserts at the top of these chains, so every pass moves our jump back on top.

use std::io;
use std::net::Ipv4Addr;
use std::process::{ExitStatus, Stdio};
use std::time::Duration;

use tokio::io::AsyncWriteExt as _;
use tokio::process::Command;
use tokio_util::sync::CancellationToken;

use super::isolation::{FORWARD, Isolation};
use super::{BUILD_BRIDGE, CONTAINER_RANGE, INTERFACE, MESH_RANGE};

// Docker drops forwarded traffic between a bridge and another interface; `DOCKER-USER` runs first.
const FORWARD_FROM: &str = "DOCKER-USER";
// Same-bridge packets pass iptables only while br_netfilter is loaded and this is 1.
const BRIDGE_FILTERED: &str = "/proc/sys/net/bridge/bridge-nf-call-iptables";

// Rules are written as `iptables -S` lists them, so the listing can be checked line for line.
struct Chain<'a> {
    table: &'static str,
    from: &'static str,
    name: &'static str,
    rules: Vec<Vec<&'a str>>,
}

fn chains(dns_bridge: Option<&str>) -> [Chain<'_>; 4] {
    let rules = |rules: &[&[&'static str]]| -> Vec<Vec<&'static str>> {
        rules.iter().map(|rule| rule.to_vec()).collect()
    };
    let mut input = rules(&[&BUILD_TO_HOST_RULE, &MESH_TO_HOST_RULE]);
    if let Some(bridge) = dns_bridge {
        input.extend(["udp", "tcp"].map(|protocol| dns_rule(bridge, protocol)));
    }
    [
        Chain {
            table: "raw",
            from: "PREROUTING",
            name: "MERIDIAN-PREROUTING",
            rules: rules(&[
                &MESH_IN_RULE,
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
            rules: rules(&[&SERVERS_RULE, &CONTAINERS_TO_SERVERS_RULE]),
        },
        Chain {
            table: "nat",
            from: "POSTROUTING",
            name: "MERIDIAN-POSTROUTING",
            rules: rules(&[&KEEP_ADDRESS_RULE]),
        },
        Chain {
            table: "filter",
            from: "INPUT",
            name: "MERIDIAN-INPUT",
            rules: input,
        },
    ]
}

// Docker 28+ drops, in raw, container packets not from their bridge; accept the mesh's first.
const MESH_IN_RULE: [&str; 6] = ["-d", CONTAINER_RANGE, "-i", INTERFACE, "-j", "ACCEPT"];

// Builds run untrusted repo code: keep them off every private, CGNAT and link-local address.
const BUILD_TO_PRIVATE_RULES: [[&str; 6]; 5] = [
    ["-d", "10.0.0.0/8", "-i", BUILD_BRIDGE, "-j", "DROP"],
    ["-d", "172.16.0.0/12", "-i", BUILD_BRIDGE, "-j", "DROP"],
    ["-d", "192.168.0.0/16", "-i", BUILD_BRIDGE, "-j", "DROP"],
    ["-d", "100.64.0.0/10", "-i", BUILD_BRIDGE, "-j", "DROP"],
    ["-d", "169.254.0.0/16", "-i", BUILD_BRIDGE, "-j", "DROP"],
];

const BUILD_TO_HOST_RULE: [&str; 4] = ["-i", BUILD_BRIDGE, "-j", "DROP"];

// Other servers reach this one's containers and registry, both forwarded, never the host's sshd and the like.
const MESH_TO_HOST_RULE: [&str; 11] = [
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

// ufw drops unasked host traffic; match by bridge, not source, since the LAN can forge a container's address.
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

// Other servers, which WireGuard says are who they are, pass the drop below.
const SERVERS_RULE: [&str; 6] = ["-s", MESH_RANGE, "-i", INTERFACE, "-j", "RETURN"];

// The registry has no auth and hosts run sshd: containers must not reach any server's own address.
const CONTAINERS_TO_SERVERS_RULE: [&str; 11] = [
    "-s",
    CONTAINER_RANGE,
    "-d",
    MESH_RANGE,
    "-m",
    "conntrack",
    "!",
    "--ctstate",
    "RELATED,ESTABLISHED",
    "-j",
    "DROP",
];

// Skip Docker's masquerade so other nodes' proxies see the container's own address.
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

const LOCK_WAIT: &str = "10";
const CALL_TIMEOUT: Duration = Duration::from_secs(30);

#[derive(Debug, thiserror::Error)]
pub enum FirewallError {
    #[error("{command}")]
    Spawn {
        command: String,
        #[source]
        source: io::Error,
    },
    #[error("{command}: {status}: {output}")]
    Failed {
        command: String,
        status: ExitStatus,
        output: String,
    },
    #[error("{command}: no answer within {}s", CALL_TIMEOUT.as_secs())]
    TimedOut { command: String },
    #[error("{command}: stopped by shutdown")]
    Cancelled { command: String },
}

pub(super) async fn ensure_rules(
    dns_bridge: Option<&str>,
    shutdown: &CancellationToken,
) -> Result<(), FirewallError> {
    for chain in &chains(dns_bridge) {
        ensure_chain(chain, shutdown).await?;
    }
    Ok(())
}

/// Writes who may reach whom among containers, whole and in one step.
pub(super) async fn isolate(
    isolation: &Isolation,
    shutdown: &CancellationToken,
) -> Result<(), FirewallError> {
    new_chain("filter", FORWARD_FROM, shutdown).await?;
    let listed = iptables(&["-t", "filter", "-S"], shutdown).await?;
    let rules = isolation.rules(&isolation.stale(&listed));
    run(
        "iptables-restore",
        &["-w", LOCK_WAIT, "--noflush"],
        Some(&rules),
        shutdown,
    )
    .await?;
    ensure_jump("filter", FORWARD_FROM, FORWARD, shutdown).await
}

/// False where two containers of one server reach each other past these rules.
pub(super) async fn filters_bridge() -> bool {
    tokio::fs::read_to_string(BRIDGE_FILTERED)
        .await
        .is_ok_and(|value| value.trim() == "1")
}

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
        // Emptying first also drops rules an older meridian-node added.
        iptables(&["-t", table, "-F", name], shutdown).await?;
        for rule in rules {
            iptables(&[&["-t", table, "-A", name], &rule[..]].concat(), shutdown).await?;
        }
    }
    ensure_jump(table, from, name, shutdown).await
}

async fn ensure_jump(
    table: &str,
    from: &str,
    name: &str,
    shutdown: &CancellationToken,
) -> Result<(), FirewallError> {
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

// Only exit 1 means missing; anything else says nothing, and inserting could add the rule twice.
async fn present(check: &[&str], shutdown: &CancellationToken) -> Result<bool, FirewallError> {
    match iptables(check, shutdown).await {
        Ok(_) => Ok(true),
        Err(FirewallError::Failed { status, .. }) if status.code() == Some(1) => Ok(false),
        Err(err) => Err(err),
    }
}

async fn iptables(args: &[&str], shutdown: &CancellationToken) -> Result<String, FirewallError> {
    run(
        "iptables",
        &[&["-w", LOCK_WAIT], args].concat(),
        None,
        shutdown,
    )
    .await
}

/// Ends the connections the kernel tracks to and from each address, so one let through for the
/// project that held it stops once another holds it. None to end is no failure.
pub(super) async fn cut(addresses: &[Ipv4Addr], shutdown: &CancellationToken) {
    for address in addresses {
        let address = address.to_string();
        for side in ["-s", "-d"] {
            match run("conntrack", &["-D", side, &address], None, shutdown).await {
                Ok(_) | Err(FirewallError::Failed { .. }) => {}
                Err(err) => tracing::warn!(
                    "connections of {address} weren't cut: {}",
                    meridian_proto::runtime::report(&err)
                ),
            }
        }
    }
}

async fn run(
    program: &str,
    args: &[&str],
    input: Option<&str>,
    shutdown: &CancellationToken,
) -> Result<String, FirewallError> {
    let command = || format!("{program} {}", args.join(" "));
    let spawn = |source| FirewallError::Spawn {
        command: command(),
        source,
    };
    let mut child = Command::new(program)
        .args(args)
        .stdin(if input.is_some() {
            Stdio::piped()
        } else {
            Stdio::null()
        })
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .kill_on_drop(true)
        .spawn()
        .map_err(spawn)?;
    let stdin = child.stdin.take();
    let output = async {
        // Closed once written: the program reads to the end before it changes anything. One that
        // exits before reading it all says why on stderr, which is still read below.
        if let (Some(mut stdin), Some(input)) = (stdin, input) {
            let written = async {
                stdin.write_all(input.as_bytes()).await?;
                stdin.shutdown().await
            };
            if let Err(err) = written.await
                && err.kind() != io::ErrorKind::BrokenPipe
            {
                return Err(err);
            }
        }
        child.wait_with_output().await
    };
    let output = tokio::select! {
        output = tokio::time::timeout(CALL_TIMEOUT, output) => output
            .map_err(|_| FirewallError::TimedOut { command: command() })?
            .map_err(spawn)?,
        () = shutdown.cancelled() => return Err(FirewallError::Cancelled { command: command() }),
    };
    if output.status.success() {
        return Ok(String::from_utf8_lossy(&output.stdout).into_owned());
    }
    let mut text = String::from_utf8_lossy(&output.stdout).into_owned();
    text.push_str(&String::from_utf8_lossy(&output.stderr));
    Err(FirewallError::Failed {
        command: command(),
        status: output.status,
        output: text.trim().to_owned(),
    })
}
