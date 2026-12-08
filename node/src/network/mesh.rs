//! `meridian0` as Meridian says: its address, the route that sends every server and every node's
//! containers through it, and its peers. The installer made it, with its key, which stays there.

use std::collections::BTreeMap;
use std::io;
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use std::process::{ExitStatus, Stdio};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use meridian_proto::node::mesh::{self, Peer, WireGuard};
use tokio::process::Command;
use tokio_util::sync::CancellationToken;

use super::INTERFACE;

/// Ahead of the rules a VPN on the server adds: a route another table holds for part of the
/// containers' range never takes the mesh's traffic.
const RULE_PREF: &str = "5200";
const RULE: [&str; 4] = ["to", mesh::ROUTE, "lookup", "main"];

const CALL_TIMEOUT: Duration = Duration::from_secs(10);

/// A peer with no handshake for this long is set again, so a DNS name is resolved again: past
/// WireGuard's 120 s rekey, which a keepalive peer always reaches, as `reresolve-dns.sh` does.
const QUIET_SECONDS: u64 = 135;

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

/// `previous` is what was last applied in full, by this process: None after a restart.
pub(super) async fn apply(
    wg: &WireGuard,
    previous: Option<&WireGuard>,
    shutdown: &CancellationToken,
) -> Result<(), MeshError> {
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
    sync_peers(&wg.peers, previous, shutdown).await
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
    /// The last handshake, in seconds since the epoch: 0 for none.
    handshake: u64,
}

/// The peers of `wg show <interface> dump`; its first line is the interface's own, with its private
/// key, and is skipped.
fn peers(dump: &str) -> BTreeMap<String, Have> {
    dump.lines()
        .skip(1)
        .filter_map(|line| {
            let fields: Vec<&str> = line.split('\t').collect();
            let [key, _, endpoint, allowed, handshake, _, _, keepalive] = fields[..] else {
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
                    handshake: handshake.parse().unwrap_or(0),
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

/// Whether `peer` needs setting. An address is set again whenever the peer roamed off it. A DNS
/// name can't be compared with the address WireGuard resolved it to, so it is set again when it
/// isn't the name `before` set, or this process set none, and when the peer has gone quiet, which
/// resolves it again should the name have moved.
fn stale(peer: &Peer, have: Option<&Have>, before: Option<&Peer>, now: u64) -> bool {
    let Some(have) = have else {
        return true;
    };
    let mut allowed = peer.allowed.clone();
    allowed.sort();
    let endpoint_moved = peer.endpoint.as_deref().is_some_and(|want| {
        if have.endpoint.is_none() {
            return true;
        }
        if want.parse::<SocketAddr>().is_ok() {
            return have.endpoint.as_deref() != Some(want);
        }
        let renamed = before.is_none_or(|before| before.endpoint.as_deref() != Some(want));
        renamed || now.saturating_sub(have.handshake) > QUIET_SECONDS
    });
    have.allowed != allowed || have.keepalive != Some(mesh::KEEPALIVE_SECONDS) || endpoint_moved
}

async fn sync_peers(
    want: &[Peer],
    previous: Option<&WireGuard>,
    shutdown: &CancellationToken,
) -> Result<(), MeshError> {
    let dump = run("wg", &["show", INTERFACE, "dump"], shutdown).await?;
    let have = peers(&dump);
    let keepalive = mesh::KEEPALIVE_SECONDS.to_string();
    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |since| since.as_secs());
    for peer in want {
        let before = previous.and_then(|wg| wg.peers.iter().find(|p| p.key == peer.key));
        if mesh::key(&peer.key).is_none() || !stale(peer, have.get(&peer.key), before, now) {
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
    const NOW: u64 = 1_000_000;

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
                handshake: 0,
            }
        );
        assert_eq!(
            peers["other"],
            Have {
                endpoint: None,
                allowed: vec![],
                keepalive: None,
                handshake: 0,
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
            handshake: NOW - 30,
        };
        let stale = |peer: &Peer, have: Option<&Have>| stale(peer, have, Some(peer), NOW);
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

    #[test]
    fn sets_a_dns_name_again_when_it_changed_or_went_quiet() {
        let peer = |endpoint: &str| Peer {
            key: KEY.into(),
            endpoint: Some(endpoint.to_owned()),
            allowed: vec!["10.0.0.2/32".into()],
        };
        let have = |handshake: u64| Have {
            endpoint: Some("5.6.7.8:51820".into()),
            allowed: vec!["10.0.0.2/32".into()],
            keepalive: Some(25),
            handshake,
        };
        let a = peer("a.example.com:51820");
        let b = peer("b.example.com:51820");
        let fresh = have(NOW - 30);
        assert!(!super::stale(&a, Some(&fresh), Some(&a), NOW));
        // Another name, or none this process set.
        assert!(super::stale(&b, Some(&fresh), Some(&a), NOW));
        assert!(super::stale(&a, Some(&fresh), None, NOW));
        // Quiet past a rekey, or never heard.
        assert!(super::stale(&a, Some(&have(NOW - 200)), Some(&a), NOW));
        assert!(super::stale(&a, Some(&have(0)), Some(&a), NOW));
        // An address is never set again only for being quiet.
        let ip = peer("5.6.7.8:51820");
        assert!(!super::stale(&ip, Some(&have(0)), None, NOW));
    }
}
