// Docker inserts at the top of these chains, so every pass moves our jump back on top.

use std::io;
use std::net::Ipv4Addr;
use std::process::{ExitStatus, Stdio};
use std::time::Duration;

use tokio::io::AsyncWriteExt as _;
use tokio::process::Command;
use tokio_util::sync::CancellationToken;

use super::isolation::{FORWARD, Isolation, KEEP, SERVERS};
use super::{BUILD_BRIDGE, CONTAINER_RANGE, NETWORK, PRIVATE_RANGES};

// Docker drops forwarded traffic between a bridge and another interface; `DOCKER-USER` runs first.
const FORWARD_FROM: &str = "DOCKER-USER";
// Same-bridge packets pass iptables only while br_netfilter is loaded and this is 1.
const BRIDGE_FILTERED: &str = "/proc/sys/net/bridge/bridge-nf-call-iptables";

// Rules are written as `iptables -S` lists them, so the listing can be checked line for line.
struct Chain {
    table: &'static str,
    from: &'static str,
    name: &'static str,
    rules: Vec<Vec<String>>,
}

/// The rules that change only with the server's own settings; [`isolate`] writes the rest.
fn chains(dns_bridge: Option<&str>, private: Option<&str>) -> [Chain; 2] {
    let rule = |words: &[&str]| words.iter().map(|&w| w.to_owned()).collect::<Vec<_>>();
    let mut raw: Vec<Vec<String>> = Vec::new();
    let mut input = vec![rule(&["-i", BUILD_BRIDGE, "-j", "DROP"])];
    if let Some(private) = private {
        // Docker 28+ drops, in raw, container packets not from their bridge.
        raw.push(rule(&[
            "-d",
            CONTAINER_RANGE,
            "-i",
            private,
            "-j",
            "ACCEPT",
        ]));
        // Other servers reach this one's containers, never the bridge's own address.
        input.push(rule(&[
            "-d",
            CONTAINER_RANGE,
            "-i",
            private,
            "-m",
            "conntrack",
            "!",
            "--ctstate",
            "RELATED,ESTABLISHED",
            "-j",
            "DROP",
        ]));
    }
    // Builds run untrusted repo code: keep them off every private, CGNAT and link-local address.
    for range in PRIVATE_RANGES {
        raw.push(rule(&["-d", range, "-i", BUILD_BRIDGE, "-j", "DROP"]));
    }
    // ufw drops unasked host traffic; match by bridge, not source, which can be forged.
    if let Some(bridge) = dns_bridge {
        for protocol in ["udp", "tcp"] {
            input.push(rule(&[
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
            ]));
        }
    }
    // Apps reach the server for DNS alone; replies to what the server opened still come back.
    input.push(rule(&[
        "-i",
        NETWORK,
        "-m",
        "conntrack",
        "!",
        "--ctstate",
        "RELATED,ESTABLISHED",
        "-j",
        "DROP",
    ]));
    [
        Chain {
            table: "raw",
            from: "PREROUTING",
            name: "MERIDIAN-PREROUTING",
            rules: raw,
        },
        Chain {
            table: "filter",
            from: "INPUT",
            name: "MERIDIAN-INPUT",
            rules: input,
        },
    ]
}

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
    private: Option<&str>,
    shutdown: &CancellationToken,
) -> Result<(), FirewallError> {
    for chain in &chains(dns_bridge, private) {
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
    ensure_jump("mangle", "PREROUTING", SERVERS, shutdown).await?;
    ensure_jump("mangle", "FORWARD", FORWARD, shutdown).await?;
    ensure_jump("nat", "POSTROUTING", KEEP, shutdown).await?;
    ensure_jump("filter", FORWARD_FROM, FORWARD, shutdown).await
}

/// False where two containers of one server reach each other past these rules.
pub(super) async fn filters_bridge() -> bool {
    tokio::fs::read_to_string(BRIDGE_FILTERED)
        .await
        .is_ok_and(|value| value.trim() == "1")
}

async fn ensure_chain(chain: &Chain, shutdown: &CancellationToken) -> Result<(), FirewallError> {
    let Chain {
        table,
        from,
        name,
        ref rules,
    } = *chain;
    new_chain(table, name, shutdown).await?;
    if !holds_just(chain, shutdown).await? {
        // Emptied first, so rules it held before go.
        iptables(&["-t", table, "-F", name], shutdown).await?;
        for rule in rules {
            let rule: Vec<&str> = rule.iter().map(String::as_str).collect();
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

async fn holds_just(chain: &Chain, shutdown: &CancellationToken) -> Result<bool, FirewallError> {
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
