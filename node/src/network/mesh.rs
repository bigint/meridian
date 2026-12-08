//! `meridian0` as Meridian says: its address, the route that sends every server and every node's
//! containers through it, and its peers. The installer made it, with its key, which stays there.

use std::collections::BTreeMap;
use std::io;
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use std::process::{ExitStatus, Stdio};
use std::time::Duration;

use meridian_proto::node::mesh::{self, Peer, WireGuard};
use tokio::process::Command;
use tokio_util::sync::CancellationToken;

use super::INTERFACE;

/// Ahead of the rules a VPN on the server adds: a route another table holds for part of the
/// containers' range never takes the mesh's traffic.
const RULE_PREF: &str = "5200";
const RULE: [&str; 4] = ["to", mesh::ROUTE, "lookup", "main"];

const CALL_TIMEOUT: Duration = Duration::from_secs(10);

#[derive(Debug, thiserror::Error)]
pub enum MeshError {
    #[error("{INTERFACE} isn't on this server: run Meridian's installer again")]
    NoInterface,
    #[error("{program} {args}")]
    Spawn {
        program: &'static str,
        args: String,
        #[source]
        source: io::Error,
    },
    #[error("{program} {args}: {status}: {output}")]
    Failed {
        program: &'static str,
        args: String,
        status: ExitStatus,
        output: String,
    },
    #[error("{program} {args}: no answer within {}s", CALL_TIMEOUT.as_secs())]
    TimedOut { program: &'static str, args: String },
    #[error("{program} {args}: stopped by shutdown")]
    Cancelled { program: &'static str, args: String },
}

pub(super) async fn ensure_rules(shutdown: &CancellationToken) -> Result<(), MeshError> {
    let listed = run("ip", &["-4", "rule", "show", "pref", RULE_PREF], shutdown).await?;
    let want = format!("{RULE_PREF}:\tfrom all {}", RULE.join(" "));
    let have: Vec<&str> = listed.lines().filter(|line| !line.is_empty()).collect();
    if have != [want.as_str()] {
        for _ in &have {
            run("ip", &["-4", "rule", "del", "pref", RULE_PREF], shutdown).await?;
        }
        let add = [&["-4", "rule", "add", "pref", RULE_PREF][..], &RULE[..]].concat();
        run("ip", &add, shutdown).await?;
    }
    Ok(())
}

pub(super) async fn apply(wg: &WireGuard, shutdown: &CancellationToken) -> Result<(), MeshError> {
    match run("ip", &["-o", "link", "show", "dev", INTERFACE], shutdown).await {
        Err(MeshError::Failed { output, .. }) if output.contains("does not exist") => {
            return Err(MeshError::NoInterface);
        }
        listed => listed?,
    };
    if let Some(address) = wg.address {
        ensure_address(address, shutdown).await?;
    }
    let mtu = mesh::MTU.to_string();
    run(
        "ip",
        &["link", "set", INTERFACE, "mtu", &mtu, "up"],
        shutdown,
    )
    .await?;
    run(
        "ip",
        &["-4", "route", "replace", mesh::ROUTE, "dev", INTERFACE],
        shutdown,
    )
    .await?;
    sync_peers(&wg.peers, shutdown).await
}

async fn ensure_address(address: Ipv4Addr, shutdown: &CancellationToken) -> Result<(), MeshError> {
    let want = format!("{address}/{}", mesh::PREFIX);
    let listed = run(
        "ip",
        &["-4", "-o", "address", "show", "dev", INTERFACE],
        shutdown,
    )
    .await?;
    let have = addresses(&listed);
    if have == [want.as_str()] {
        return Ok(());
    }
    for old in have.iter().filter(|old| **old != want) {
        run("ip", &["address", "del", old, "dev", INTERFACE], shutdown).await?;
    }
    if !have.contains(&want.as_str()) {
        run("ip", &["address", "add", &want, "dev", INTERFACE], shutdown).await?;
    }
    Ok(())
}

/// The `inet` addresses of `ip -o address show`.
fn addresses(listed: &str) -> Vec<&str> {
    listed
        .lines()
        .filter_map(|line| {
            let mut words = line.split_whitespace();
            words.find(|word| *word == "inet")?;
            words.next()
        })
        .collect()
}

#[derive(Debug, PartialEq, Eq)]
struct Have {
    endpoint: Option<String>,
    allowed: Vec<String>,
    keepalive: Option<u16>,
}

/// The peers of `wg show <interface> dump`; its first line is the interface's own, with its private
/// key, and is skipped.
fn peers(dump: &str) -> BTreeMap<String, Have> {
    dump.lines()
        .skip(1)
        .filter_map(|line| {
            let fields: Vec<&str> = line.split('\t').collect();
            let [key, _, endpoint, allowed, _, _, _, keepalive] = fields[..] else {
                return None;
            };
            let mut allowed: Vec<String> = allowed
                .split(',')
                .filter(|a| !a.is_empty() && *a != "(none)")
                .map(str::to_owned)
                .collect();
            allowed.sort();
            Some((
                key.to_owned(),
                Have {
                    endpoint: (endpoint != "(none)").then(|| endpoint.to_owned()),
                    allowed,
                    keepalive: keepalive.parse().ok(),
                },
            ))
        })
        .collect()
}

pub(super) async fn peers_from(
    shutdown: &CancellationToken,
) -> Result<BTreeMap<String, IpAddr>, MeshError> {
    let listed = run("wg", &["show", INTERFACE, "endpoints"], shutdown).await?;
    Ok(public_endpoints(&listed))
}

/// The public addresses of `wg show <interface> endpoints`, by key: a peer behind NAT shows the
/// NAT's, and one on this server's network its private one, left out.
fn public_endpoints(listed: &str) -> BTreeMap<String, IpAddr> {
    listed
        .lines()
        .filter_map(|line| {
            let (key, endpoint) = line.split_once('\t')?;
            let ip = match endpoint.trim().parse::<SocketAddr>().ok()?.ip() {
                IpAddr::V6(v6) => v6.to_ipv4_mapped().map_or(IpAddr::V6(v6), IpAddr::V4),
                ip @ IpAddr::V4(_) => ip,
            };
            mesh::is_public(ip).then(|| (key.to_owned(), ip))
        })
        .collect()
}

/// Whether `peer` needs setting: a DNS name is set once, since WireGuard keeps the address it
/// resolved to; an address is set again whenever the peer roamed off it.
fn stale(peer: &Peer, have: Option<&Have>) -> bool {
    let Some(have) = have else {
        return true;
    };
    let mut allowed = peer.allowed.clone();
    allowed.sort();
    let endpoint_moved = peer.endpoint.as_deref().is_some_and(|want| {
        have.endpoint.is_none()
            || (want.parse::<SocketAddr>().is_ok() && have.endpoint.as_deref() != Some(want))
    });
    have.allowed != allowed || have.keepalive != Some(mesh::KEEPALIVE_SECONDS) || endpoint_moved
}

async fn sync_peers(want: &[Peer], shutdown: &CancellationToken) -> Result<(), MeshError> {
    let dump = run("wg", &["show", INTERFACE, "dump"], shutdown).await?;
    let have = peers(&dump);
    let keepalive = mesh::KEEPALIVE_SECONDS.to_string();
    for peer in want {
        if mesh::key(&peer.key).is_none() || !stale(peer, have.get(&peer.key)) {
            continue;
        }
        let allowed = peer.allowed.join(",");
        let mut args = vec![
            "set",
            INTERFACE,
            "peer",
            &peer.key,
            "persistent-keepalive",
            &keepalive,
            "allowed-ips",
            &allowed,
        ];
        if let Some(endpoint) = &peer.endpoint {
            args.extend(["endpoint", endpoint]);
        }
        run("wg", &args, shutdown).await?;
    }
    for key in have.keys() {
        if !want.iter().any(|peer| &peer.key == key) {
            run("wg", &["set", INTERFACE, "peer", key, "remove"], shutdown).await?;
        }
    }
    Ok(())
}

async fn run(
    program: &'static str,
    args: &[&str],
    shutdown: &CancellationToken,
) -> Result<String, MeshError> {
    let joined = || args.join(" ");
    let output = Command::new(program)
        .args(args)
        .stdin(Stdio::null())
        .kill_on_drop(true)
        .output();
    let output = tokio::select! {
        output = tokio::time::timeout(CALL_TIMEOUT, output) => output
            .map_err(|_| MeshError::TimedOut { program, args: joined() })?
            .map_err(|source| MeshError::Spawn { program, args: joined(), source })?,
        () = shutdown.cancelled() => return Err(MeshError::Cancelled { program, args: joined() }),
    };
    if output.status.success() {
        return Ok(String::from_utf8_lossy(&output.stdout).into_owned());
    }
    let mut text = String::from_utf8_lossy(&output.stdout).into_owned();
    text.push_str(&String::from_utf8_lossy(&output.stderr));
    Err(MeshError::Failed {
        program,
        args: joined(),
        status: output.status,
        output: text.trim().to_owned(),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_public_endpoints_say_where_a_peer_dials_from() {
        let listed = "a=\t49.205.202.238:40123\nb=\t(none)\nc=\t192.168.0.5:51820\nd=\t[::ffff:51.68.212.117]:51820\ne=\t51.79.158.236:51820\n";
        let seen = public_endpoints(listed);
        assert_eq!(
            seen.into_iter().collect::<Vec<_>>(),
            [
                ("a=".to_owned(), "49.205.202.238".parse().unwrap()),
                ("d=".to_owned(), "51.68.212.117".parse().unwrap()),
                ("e=".to_owned(), "51.79.158.236".parse().unwrap()),
            ]
        );
    }

    const KEY: &str = "xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=";

    #[test]
    fn reads_inet_addresses() {
        let listed = "7: meridian0    inet 10.0.0.2/22 scope global meridian0\\       valid_lft forever preferred_lft forever\n";
        assert_eq!(addresses(listed), ["10.0.0.2/22"]);
        assert_eq!(addresses(""), [] as [&str; 0]);
    }

    #[test]
    fn reads_peers_past_the_interface_line() {
        let dump = format!(
            "private\tpublic\t51820\toff\n{KEY}\t(none)\t1.2.3.4:51820\t10.0.8.0/22,10.0.0.2/32\t0\t0\t0\t25\nother\t(none)\t(none)\t(none)\t0\t0\t0\toff\n"
        );
        let peers = peers(&dump);
        assert_eq!(
            peers[KEY],
            Have {
                endpoint: Some("1.2.3.4:51820".into()),
                allowed: vec!["10.0.0.2/32".into(), "10.0.8.0/22".into()],
                keepalive: Some(25),
            }
        );
        assert_eq!(
            peers["other"],
            Have {
                endpoint: None,
                allowed: vec![],
                keepalive: None,
            }
        );
    }

    #[test]
    fn sets_a_peer_only_when_it_changed() {
        let peer = |endpoint: Option<&str>| Peer {
            key: KEY.into(),
            endpoint: endpoint.map(str::to_owned),
            allowed: vec!["10.0.8.0/22".into(), "10.0.0.2/32".into()],
        };
        let have = |endpoint: Option<&str>| Have {
            endpoint: endpoint.map(str::to_owned),
            allowed: vec!["10.0.0.2/32".into(), "10.0.8.0/22".into()],
            keepalive: Some(25),
        };
        assert!(stale(&peer(None), None));
        assert!(!stale(&peer(None), Some(&have(Some("5.6.7.8:9")))));
        assert!(!stale(
            &peer(Some("1.2.3.4:51820")),
            Some(&have(Some("1.2.3.4:51820")))
        ));
        assert!(stale(
            &peer(Some("1.2.3.4:51820")),
            Some(&have(Some("5.6.7.8:9")))
        ));
        assert!(!stale(
            &peer(Some("a.example.com:51820")),
            Some(&have(Some("5.6.7.8:9")))
        ));
        assert!(stale(&peer(Some("a.example.com:51820")), Some(&have(None))));
        let mut lost = have(None);
        lost.allowed.pop();
        assert!(stale(&peer(None), Some(&lost)));
    }
}
