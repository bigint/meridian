// Tailscale's table 52 holds every accepted route; these rules use it only for container subnets and the tailnet.

use std::io;
use std::process::{ExitStatus, Stdio};
use std::time::Duration;

use tokio::process::Command;
use tokio_util::sync::CancellationToken;

use super::{CONTAINER_RANGE, TAILNET_RANGE};

const TAILSCALE_TABLE: &str = "52";
const TAILNET_RANGE_V6: &str = "fd7a:115c:a1e0::/48";

// Priorities sit ahead of Tailscale's first rule (5210).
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

const CALL_TIMEOUT: Duration = Duration::from_secs(10);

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

pub(super) async fn ensure_rules(shutdown: &CancellationToken) -> Result<(), RoutingError> {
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
