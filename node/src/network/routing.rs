//! The policy routing rules that keep this server's use of the tailnet to
//! the tailnet itself and Meridian's container subnets. A node and the
//! control server accept the tailnet's subnet routes, to reach the other
//! nodes' containers, and Tailscale can't accept some routes and not
//! others: it puts every one in its own table, 52, which its rule at
//! priority 5270 sends everything to. Another device's routes, such as an
//! app connector's for whole services' addresses, would then take this
//! server's traffic to them, Cloudflare's tunnel and the image registries
//! among it, through that device. These rules, ahead of Tailscale's, look
//! up table 52 only for the container subnets and the tailnet's own
//! addresses, and the host's main table for the rest, which goes out the
//! way it did before. What the main table has no route for falls through
//! to Tailscale's rules. Added with the `ip` binary when missing.

use std::io;
use std::process::{ExitStatus, Stdio};
use std::time::Duration;

use tokio::process::Command;
use tokio_util::sync::CancellationToken;

use super::{CONTAINER_RANGE, TAILNET_RANGE};

/// Tailscale's own table, where it keeps every route of the tailnet's.
const TAILSCALE_TABLE: &str = "52";
/// Tailscale's IPv6 range: every device's tailnet address.
const TAILNET_RANGE_V6: &str = "fd7a:115c:a1e0::/48";

/// One rule: its family, its priority, ahead of Tailscale's first (5210),
/// and what it matches and looks up, as `ip rule add` takes them after
/// `pref`.
struct Rule {
    family: &'static str,
    pref: &'static str,
    args: &'static [&'static str],
}

const RULES: [Rule; 5] = [
    Rule {
        family: "-4",
        pref: "5200",
        args: &["to", CONTAINER_RANGE, "lookup", TAILSCALE_TABLE],
    },
    Rule {
        family: "-4",
        pref: "5201",
        args: &["to", TAILNET_RANGE, "lookup", TAILSCALE_TABLE],
    },
    Rule {
        family: "-4",
        pref: "5202",
        args: &["lookup", "main"],
    },
    Rule {
        family: "-6",
        pref: "5201",
        args: &["to", TAILNET_RANGE_V6, "lookup", TAILSCALE_TABLE],
    },
    Rule {
        family: "-6",
        pref: "5202",
        args: &["lookup", "main"],
    },
];

/// How long one `ip` call may take.
const CALL_TIMEOUT: Duration = Duration::from_secs(10);

/// An `ip` call failed.
#[derive(Debug, thiserror::Error)]
pub enum RoutingError {
    #[error("ip {args}")]
    Spawn {
        args: String,
        #[source]
        source: io::Error,
    },
    #[error("ip {args}: {status}: {output}")]
    Failed {
        args: String,
        status: ExitStatus,
        output: String,
    },
    #[error("ip {args}: no answer within {}s", CALL_TIMEOUT.as_secs())]
    TimedOut { args: String },
    #[error("ip {args}: stopped by shutdown")]
    Cancelled { args: String },
}

/// Makes each rule stand at its priority, alone there: a priority that
/// holds anything else is emptied first. Only IPv4's on a host with IPv6
/// off.
pub(super) async fn ensure_rules(shutdown: &CancellationToken) -> Result<(), RoutingError> {
    // A host with IPv6 off takes no IPv6 rule, and has no IPv6 route of
    // Tailscale's to keep off.
    let ipv6 = tokio::fs::try_exists("/proc/net/if_inet6")
        .await
        .unwrap_or(false);
    for rule in RULES.iter().filter(|rule| ipv6 || rule.family != "-6") {
        let listed = ip(&[rule.family, "rule", "show", "pref", rule.pref], shutdown).await?;
        let want = format!("{}:\tfrom all {}", rule.pref, rule.args.join(" "));
        let have: Vec<&str> = listed.lines().filter(|line| !line.is_empty()).collect();
        if have == [want.as_str()] {
            continue;
        }
        for _ in &have {
            ip(&[rule.family, "rule", "del", "pref", rule.pref], shutdown).await?;
        }
        let add = [&[rule.family, "rule", "add", "pref", rule.pref], rule.args].concat();
        ip(&add, shutdown).await?;
    }
    Ok(())
}

/// Runs `ip <args>`, killed after [`CALL_TIMEOUT`] or if meridian-node is
/// shutting down; what it printed.
async fn ip(args: &[&str], shutdown: &CancellationToken) -> Result<String, RoutingError> {
    let joined = || args.join(" ");
    let output = Command::new("ip")
        .args(args)
        .stdin(Stdio::null())
        .kill_on_drop(true)
        .output();
    let output = tokio::select! {
        output = tokio::time::timeout(CALL_TIMEOUT, output) => output
            .map_err(|_| RoutingError::TimedOut { args: joined() })?
            .map_err(|source| RoutingError::Spawn { args: joined(), source })?,
        () = shutdown.cancelled() => return Err(RoutingError::Cancelled { args: joined() }),
    };
    if output.status.success() {
        return Ok(String::from_utf8_lossy(&output.stdout).into_owned());
    }
    let mut text = String::from_utf8_lossy(&output.stdout).into_owned();
    text.push_str(&String::from_utf8_lossy(&output.stderr));
    Err(RoutingError::Failed {
        args: joined(),
        status: output.status,
        output: text.trim().to_owned(),
    })
}
