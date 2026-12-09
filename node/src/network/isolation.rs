// Who may reach whom among containers: a container reaches its own project's, on any node, and the proxy.

use std::collections::{BTreeMap, BTreeSet};
use std::net::Ipv4Addr;
use uuid::Uuid;

#[cfg(any(target_os = "linux", test))]
use super::{CONTAINER_RANGE, INTERFACE, MESH_RANGE};

#[cfg(any(target_os = "linux", test))]
pub(super) const FORWARD: &str = "MERIDIAN-FORWARD";
#[cfg(any(target_os = "linux", test))]
const PROJECTS: &str = "MERIDIAN-PROJECTS";
#[cfg(any(target_os = "linux", test))]
const PROJECT_PREFIX: &str = "MERIDIAN-P-";
#[cfg(any(target_os = "linux", test))]
const ARRIVALS: &str = "MERIDIAN-ARRIVALS";
#[cfg(any(target_os = "linux", test))]
const ARRIVAL_PREFIX: &str = "MERIDIAN-A-";
#[cfg(any(target_os = "linux", test))]
const CLAIMED: &str = "MERIDIAN-CLAIMED";

/// What the forwarding rules are written from; equal values write the same rules.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Isolation {
    /// This server's containers' own network.
    pub subnet: Option<String>,
    /// This server's proxy, which every request from outside comes through; it vets its own peers.
    pub proxies: BTreeSet<Ipv4Addr>,
    /// Other servers' proxies, which pass requests on to this server's containers.
    pub peers: BTreeSet<Ipv4Addr>,
    /// This server's containers, each with its project.
    pub local: BTreeMap<Ipv4Addr, Uuid>,
    /// Other servers' containers, by project, of every project: a container here reaches its
    /// own project's, and nothing arrives here from another project's.
    pub remote: BTreeMap<Uuid, BTreeSet<Ipv4Addr>>,
}

impl Isolation {
    /// This server's addresses that, in `next`, are gone or belong to another project: their
    /// open connections were let through for a project that no longer holds them.
    pub(super) fn left(&self, next: &Self) -> Vec<Ipv4Addr> {
        self.local
            .iter()
            .filter(|&(address, project)| next.local.get(address) != Some(project))
            .map(|(&address, _)| address)
            .collect()
    }
}

#[cfg(any(target_os = "linux", test))]
impl Isolation {
    /// What `iptables-restore --noflush` reads: the chains named change in one step, so no packet
    /// meets half of them. `stale` are chains of projects no longer here, emptied and removed.
    pub(super) fn rules(&self, stale: &[String]) -> String {
        let projects = self.projects();
        let mut lines = vec!["*filter".to_owned()];
        let chains = [
            FORWARD.to_owned(),
            PROJECTS.to_owned(),
            ARRIVALS.to_owned(),
            CLAIMED.to_owned(),
        ];
        let arrivals = projects.keys().map(|name| arrival(name));
        let declared: Vec<String> = chains
            .into_iter()
            .chain(projects.keys().cloned())
            .chain(arrivals)
            .chain(stale.iter().cloned())
            .collect();
        for name in &declared {
            lines.push(format!(":{name} - [0:0]"));
        }

        let all = CONTAINER_RANGE;
        lines.push(format!(
            "-A {FORWARD} -s {all} -d {all} -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT"
        ));
        for proxy in &self.proxies {
            lines.push(format!("-A {FORWARD} -s {proxy}/32 -d {all} -j ACCEPT"));
            lines.push(format!("-A {FORWARD} -s {all} -d {proxy}/32 -j ACCEPT"));
        }
        // What arrives from another server: from the server itself or its proxy, or from a
        // container that isn't another project's. Each server checks what leaves it; this one
        // checks again against what it was told, which catches an address that changed project
        // here before the sender heard. One that started since Meridian last said is let in: its
        // own server already held it to its project.
        // What a server with an endpoint relays between two without: both ends check it.
        lines.push(format!(
            "-A {FORWARD} -s {all} -d {all} -i {INTERFACE} -o {INTERFACE} -j ACCEPT"
        ));
        lines.push(format!(
            "-A {FORWARD} -s {MESH_RANGE} -d {all} -i {INTERFACE} -j ACCEPT"
        ));
        for peer in &self.peers {
            lines.push(format!(
                "-A {FORWARD} -s {peer}/32 -d {all} -i {INTERFACE} -j ACCEPT"
            ));
        }
        lines.push(format!(
            "-A {FORWARD} -s {all} -d {all} -i {INTERFACE} -j {ARRIVALS}"
        ));
        lines.push(format!(
            "-A {FORWARD} -s {all} -d {all} -i {INTERFACE} -j DROP"
        ));
        lines.push(format!("-A {FORWARD} -s {all} -d {all} -j {PROJECTS}"));
        // Only what stays among containers is dropped: a private address on the server's own
        // network, such as a database beside it, is Docker's to decide as before.
        if let Some(subnet) = self.subnet.as_deref().and_then(range) {
            lines.push(format!("-A {FORWARD} -s {all} -d {subnet} -j DROP"));
        }
        lines.push(format!(
            "-A {FORWARD} -s {all} -d {all} -o {INTERFACE} -j DROP"
        ));

        for (name, (here, everyone)) in &projects {
            let arrival = arrival(name);
            for address in here {
                lines.push(format!("-A {PROJECTS} -s {address}/32 -j {name}"));
                lines.push(format!("-A {ARRIVALS} -d {address}/32 -j {arrival}"));
            }
            for address in everyone {
                lines.push(format!("-A {name} -d {address}/32 -j ACCEPT"));
            }
            for address in everyone.difference(here) {
                lines.push(format!("-A {arrival} -s {address}/32 -j ACCEPT"));
            }
            lines.push(format!("-A {arrival} -j {CLAIMED}"));
        }
        let claimed: BTreeSet<&Ipv4Addr> = self.remote.values().flatten().collect();
        for address in claimed {
            lines.push(format!("-A {CLAIMED} -s {address}/32 -j DROP"));
        }
        lines.push(format!("-A {CLAIMED} -j ACCEPT"));
        for name in stale {
            lines.push(format!("-X {name}"));
        }
        lines.push("COMMIT".to_owned());
        lines.join("\n") + "\n"
    }

    /// The project chains in `iptables -S`'s listing that no project here has any more.
    pub(super) fn stale(&self, listed: &str) -> Vec<String> {
        let wanted = self.projects();
        listed
            .lines()
            .filter_map(|line| line.strip_prefix("-N "))
            .map(str::trim)
            .filter(|name| {
                let project = name
                    .strip_prefix(ARRIVAL_PREFIX)
                    .map(|hex| format!("{PROJECT_PREFIX}{hex}"));
                match project {
                    Some(project) => !wanted.contains_key(&project),
                    None => name.starts_with(PROJECT_PREFIX) && !wanted.contains_key(*name),
                }
            })
            .filter(|name| name.chars().all(|c| c.is_ascii_alphanumeric() || c == '-'))
            .map(str::to_owned)
            .collect()
    }

    /// Each project with a container here, by chain: who of it is here, and everyone of it.
    fn projects(&self) -> BTreeMap<String, (BTreeSet<Ipv4Addr>, BTreeSet<Ipv4Addr>)> {
        let mut projects: BTreeMap<String, (BTreeSet<Ipv4Addr>, BTreeSet<Ipv4Addr>)> =
            BTreeMap::new();
        for (&address, &project) in &self.local {
            let (here, everyone) = projects.entry(chain(project)).or_insert_with(|| {
                let elsewhere = self.remote.get(&project).cloned().unwrap_or_default();
                (BTreeSet::new(), elsewhere)
            });
            here.insert(address);
            everyone.insert(address);
        }
        projects
    }
}

// The half of the id that is all chance: iptables takes a name of 28 characters.
#[cfg(any(target_os = "linux", test))]
fn chain(project: Uuid) -> String {
    format!("{PROJECT_PREFIX}{:016x}", project.as_u64_pair().1)
}

/// The chain that checks what arrives for the project of chain `project`.
#[cfg(any(target_os = "linux", test))]
fn arrival(project: &str) -> String {
    let hex = project.strip_prefix(PROJECT_PREFIX).unwrap_or(project);
    format!("{ARRIVAL_PREFIX}{hex}")
}

// Written out again from its parts, so nothing but a range reaches a rule.
#[cfg(any(target_os = "linux", test))]
fn range(subnet: &str) -> Option<String> {
    let (network, length) = subnet.split_once('/')?;
    let network: Ipv4Addr = network.parse().ok()?;
    let length: u8 = length.parse().ok().filter(|length| *length <= 32)?;
    Some(format!("{network}/{length}"))
}

#[cfg(test)]
mod tests {
    use std::collections::HashMap;

    use super::*;

    const SUBNET: &str = "10.0.4.0/22";
    const BRIDGE: &str = "meridian";
    const MESH: &str = "meridian0";
    const PROXY: Ipv4Addr = Ipv4Addr::new(10, 0, 7, 254);
    const SHOP: Uuid = Uuid::from_u128(0x0190_0000_0000_7000_8000_0000_0000_00a1);
    const BLOG: Uuid = Uuid::from_u128(0x0190_0000_0000_7000_8000_0000_0000_00b2);
    const SHOP_WEB: Ipv4Addr = Ipv4Addr::new(10, 0, 4, 2);
    const SHOP_API: Ipv4Addr = Ipv4Addr::new(10, 0, 4, 3);
    const BLOG_WEB: Ipv4Addr = Ipv4Addr::new(10, 0, 4, 4);
    const CONNECTOR: Ipv4Addr = Ipv4Addr::new(10, 0, 4, 5);
    const SHOP_DB_ELSEWHERE: Ipv4Addr = Ipv4Addr::new(10, 0, 8, 2);
    const BLOG_DB_ELSEWHERE: Ipv4Addr = Ipv4Addr::new(10, 0, 8, 3);
    const PROXY_ELSEWHERE: Ipv4Addr = Ipv4Addr::new(10, 0, 11, 254);
    const SERVER_ELSEWHERE: Ipv4Addr = Ipv4Addr::new(10, 0, 0, 3);
    /// A project with nothing on this server.
    const MAIL: Uuid = Uuid::from_u128(0x0190_0000_0000_7000_8000_0000_0000_00c3);
    const MAIL_ELSEWHERE: Ipv4Addr = Ipv4Addr::new(10, 0, 8, 4);
    /// A container another server started that Meridian doesn't know of yet.
    const STARTING_ELSEWHERE: Ipv4Addr = Ipv4Addr::new(10, 0, 8, 9);

    fn isolation() -> Isolation {
        Isolation {
            subnet: Some(SUBNET.to_owned()),
            proxies: BTreeSet::from([PROXY]),
            peers: BTreeSet::from([PROXY_ELSEWHERE]),
            local: BTreeMap::from([(SHOP_WEB, SHOP), (SHOP_API, SHOP), (BLOG_WEB, BLOG)]),
            remote: BTreeMap::from([
                (SHOP, BTreeSet::from([SHOP_DB_ELSEWHERE])),
                (BLOG, BTreeSet::from([BLOG_DB_ELSEWHERE])),
                (MAIL, BTreeSet::from([MAIL_ELSEWHERE])),
            ]),
        }
    }

    #[derive(Debug, PartialEq, Eq)]
    enum Verdict {
        Accept,
        Drop,
        /// No rule of ours decided: Docker's own rules do.
        Dockers,
    }

    #[derive(Debug, Clone, Copy)]
    struct Packet {
        from: Ipv4Addr,
        to: Ipv4Addr,
        arrives: &'static str,
        leaves: &'static str,
        answer: bool,
    }

    /// A new connection between two of this server's containers.
    fn here(from: Ipv4Addr, to: Ipv4Addr) -> Packet {
        Packet {
            from,
            to,
            arrives: BRIDGE,
            leaves: BRIDGE,
            answer: false,
        }
    }

    /// A new connection from one of this server's containers to another server's.
    fn away(from: Ipv4Addr, to: Ipv4Addr) -> Packet {
        Packet {
            leaves: MESH,
            ..here(from, to)
        }
    }

    fn within(address: Ipv4Addr, range: &str) -> bool {
        let (network, length) = range.split_once('/').unwrap();
        let network: Ipv4Addr = network.parse().unwrap();
        let length: u32 = length.parse().unwrap();
        let mask = u32::MAX.checked_shl(32 - length).unwrap_or(0);
        address.to_bits() & mask == network.to_bits() & mask
    }

    /// What iptables would do with the packet, walking the rules as `iptables-restore` reads them.
    fn verdict(rules: &str, packet: Packet) -> Verdict {
        let mut chains: HashMap<&str, Vec<Vec<&str>>> = HashMap::new();
        for line in rules.lines() {
            let words: Vec<&str> = line.split_whitespace().collect();
            match words.as_slice() {
                ["-A", chain, rule @ ..] => chains.entry(chain).or_default().push(rule.to_vec()),
                ["-X", chain] => {
                    chains.remove(chain);
                }
                _ => {}
            }
        }
        walk(&chains, FORWARD, packet).unwrap_or(Verdict::Dockers)
    }

    fn walk(
        chains: &HashMap<&str, Vec<Vec<&str>>>,
        chain: &str,
        packet: Packet,
    ) -> Option<Verdict> {
        for rule in chains.get(chain).into_iter().flatten() {
            let mut matches = true;
            let mut target = None;
            let mut words = rule.iter();
            while let Some(&word) = words.next() {
                let mut value = || *words.next().unwrap();
                match word {
                    "-s" => matches &= within(packet.from, value()),
                    "-d" => matches &= within(packet.to, value()),
                    "-i" => matches &= packet.arrives == value(),
                    "-o" => matches &= packet.leaves == value(),
                    "-m" => assert_eq!(value(), "conntrack"),
                    "--ctstate" => {
                        assert_eq!(value(), "RELATED,ESTABLISHED");
                        matches &= packet.answer;
                    }
                    "-j" => target = Some(value()),
                    other => panic!("a rule this test can't read: {other}"),
                }
            }
            if !matches {
                continue;
            }
            match target.unwrap() {
                "ACCEPT" => return Some(Verdict::Accept),
                "DROP" => return Some(Verdict::Drop),
                jump => {
                    assert!(chains.contains_key(jump), "a jump to no chain: {jump}");
                    if let Some(verdict) = walk(chains, jump, packet) {
                        return Some(verdict);
                    }
                }
            }
        }
        None
    }

    fn rules() -> String {
        isolation().rules(&[])
    }

    #[test]
    fn a_container_reaches_its_own_project_on_its_server() {
        assert_eq!(verdict(&rules(), here(SHOP_WEB, SHOP_API)), Verdict::Accept);
        assert_eq!(verdict(&rules(), here(SHOP_API, SHOP_WEB)), Verdict::Accept);
    }

    #[test]
    fn a_container_reaches_its_own_project_on_another_server() {
        assert_eq!(
            verdict(&rules(), away(SHOP_API, SHOP_DB_ELSEWHERE)),
            Verdict::Accept
        );
    }

    #[test]
    fn a_container_does_not_reach_another_project_on_its_server() {
        assert_eq!(verdict(&rules(), here(BLOG_WEB, SHOP_API)), Verdict::Drop);
        assert_eq!(verdict(&rules(), here(SHOP_API, BLOG_WEB)), Verdict::Drop);
    }

    #[test]
    fn a_container_does_not_reach_another_project_on_another_server() {
        assert_eq!(
            verdict(&rules(), away(BLOG_WEB, SHOP_DB_ELSEWHERE)),
            Verdict::Drop
        );
    }

    #[test]
    fn a_container_does_not_reach_another_servers_proxy() {
        assert_eq!(
            verdict(&rules(), away(SHOP_WEB, PROXY_ELSEWHERE)),
            Verdict::Drop
        );
    }

    #[test]
    fn a_container_of_no_project_reaches_only_the_proxy() {
        assert_eq!(verdict(&rules(), here(CONNECTOR, PROXY)), Verdict::Accept);
        assert_eq!(verdict(&rules(), here(CONNECTOR, SHOP_API)), Verdict::Drop);
        assert_eq!(
            verdict(&rules(), away(CONNECTOR, SHOP_DB_ELSEWHERE)),
            Verdict::Drop
        );
    }

    #[test]
    fn the_proxy_reaches_every_container_and_other_servers_proxies() {
        assert_eq!(verdict(&rules(), here(PROXY, SHOP_API)), Verdict::Accept);
        assert_eq!(verdict(&rules(), here(PROXY, BLOG_WEB)), Verdict::Accept);
        assert_eq!(
            verdict(&rules(), away(PROXY, PROXY_ELSEWHERE)),
            Verdict::Accept
        );
    }

    #[test]
    fn every_container_reaches_its_servers_proxy() {
        assert_eq!(verdict(&rules(), here(BLOG_WEB, PROXY)), Verdict::Accept);
    }

    #[test]
    fn another_server_reaches_this_ones_containers() {
        let arriving = Packet {
            arrives: MESH,
            ..here(SHOP_DB_ELSEWHERE, SHOP_API)
        };
        assert_eq!(verdict(&rules(), arriving), Verdict::Accept);
    }

    /// A new connection from another server's container to one of this server's.
    fn arriving(from: Ipv4Addr, to: Ipv4Addr) -> Packet {
        Packet {
            arrives: MESH,
            ..here(from, to)
        }
    }

    #[test]
    fn another_servers_container_of_another_project_does_not_reach_this_ones() {
        assert_eq!(
            verdict(&rules(), arriving(BLOG_DB_ELSEWHERE, SHOP_API)),
            Verdict::Drop
        );
        assert_eq!(
            verdict(&rules(), arriving(SHOP_DB_ELSEWHERE, BLOG_WEB)),
            Verdict::Drop
        );
    }

    #[test]
    fn a_container_of_a_project_with_nothing_here_does_not_reach_this_servers() {
        assert_eq!(
            verdict(&rules(), arriving(MAIL_ELSEWHERE, SHOP_API)),
            Verdict::Drop
        );
    }

    /// Its server lets it reach only its own project: this one can't tell which that is yet.
    #[test]
    fn a_container_another_server_just_started_reaches_this_ones() {
        assert_eq!(
            verdict(&rules(), arriving(STARTING_ELSEWHERE, SHOP_API)),
            Verdict::Accept
        );
    }

    #[test]
    fn another_servers_proxy_reaches_this_ones_containers() {
        assert_eq!(
            verdict(&rules(), arriving(PROXY_ELSEWHERE, BLOG_WEB)),
            Verdict::Accept
        );
    }

    #[test]
    fn another_server_itself_reaches_this_ones_containers() {
        assert_eq!(
            verdict(&rules(), arriving(SERVER_ELSEWHERE, SHOP_API)),
            Verdict::Accept
        );
    }

    #[test]
    fn another_servers_container_reaches_this_ones_proxy() {
        assert_eq!(
            verdict(&rules(), arriving(BLOG_DB_ELSEWHERE, PROXY)),
            Verdict::Accept
        );
    }

    /// A server with an endpoint relays between servers that have none: each of those checks
    /// what leaves it and what arrives for it.
    #[test]
    fn what_this_server_relays_between_two_others_passes() {
        let relayed = Packet {
            arrives: MESH,
            leaves: MESH,
            ..here(BLOG_DB_ELSEWHERE, Ipv4Addr::new(10, 0, 12, 2))
        };
        assert_eq!(verdict(&rules(), relayed), Verdict::Accept);
    }

    #[test]
    fn what_arrives_for_no_container_here_is_dropped() {
        assert_eq!(
            verdict(
                &rules(),
                arriving(SHOP_DB_ELSEWHERE, Ipv4Addr::new(10, 0, 4, 77))
            ),
            Verdict::Drop
        );
    }

    #[test]
    fn what_another_server_sends_for_somewhere_beyond_the_containers_is_left_to_docker() {
        let beyond = Packet {
            arrives: MESH,
            leaves: "eth0",
            ..here(SHOP_DB_ELSEWHERE, Ipv4Addr::new(1, 1, 1, 1))
        };
        assert_eq!(verdict(&rules(), beyond), Verdict::Dockers);
    }

    #[test]
    fn the_answer_to_a_connection_already_made_passes() {
        let answer = Packet {
            answer: true,
            ..away(BLOG_WEB, SHOP_DB_ELSEWHERE)
        };
        assert_eq!(verdict(&rules(), answer), Verdict::Accept);
    }

    #[test]
    fn a_private_address_beyond_the_mesh_is_left_to_docker() {
        let database_on_the_lan = Packet {
            leaves: "eth0",
            ..here(SHOP_API, Ipv4Addr::new(10, 20, 0, 9))
        };
        assert_eq!(verdict(&rules(), database_on_the_lan), Verdict::Dockers);
    }

    #[test]
    fn a_container_that_just_started_reaches_its_project_and_is_reached() {
        let started = Ipv4Addr::new(10, 0, 4, 9);
        assert_eq!(verdict(&rules(), here(started, SHOP_API)), Verdict::Drop);
        let mut isolation = isolation();
        isolation.local.insert(started, SHOP);
        let rules = isolation.rules(&[]);
        assert_eq!(verdict(&rules, here(started, SHOP_API)), Verdict::Accept);
        assert_eq!(verdict(&rules, here(SHOP_WEB, started)), Verdict::Accept);
        assert_eq!(
            verdict(&rules, away(started, SHOP_DB_ELSEWHERE)),
            Verdict::Accept
        );
        assert_eq!(verdict(&rules, here(started, BLOG_WEB)), Verdict::Drop);
    }

    #[test]
    fn an_address_another_project_takes_over_loses_the_first_ones_reach() {
        let mut isolation = isolation();
        isolation.local.insert(SHOP_WEB, BLOG);
        let rules = isolation.rules(&[]);
        assert_eq!(verdict(&rules, here(SHOP_WEB, SHOP_API)), Verdict::Drop);
        assert_eq!(verdict(&rules, here(SHOP_WEB, BLOG_WEB)), Verdict::Accept);
    }

    #[test]
    fn a_server_whose_subnet_is_not_known_still_keeps_projects_apart_across_servers() {
        let isolation = Isolation {
            subnet: None,
            ..isolation()
        };
        let rules = isolation.rules(&[]);
        assert_eq!(
            verdict(&rules, away(BLOG_WEB, SHOP_DB_ELSEWHERE)),
            Verdict::Drop
        );
        assert_eq!(
            verdict(&rules, away(SHOP_API, SHOP_DB_ELSEWHERE)),
            Verdict::Accept
        );
    }

    #[test]
    fn a_subnet_that_is_not_one_is_never_written_into_a_rule() {
        let isolation = Isolation {
            subnet: Some("10.0.4.0/22 -j ACCEPT\nCOMMIT".to_owned()),
            ..isolation()
        };
        assert!(!isolation.rules(&[]).contains("10.0.4.0/22 -j ACCEPT"));
    }

    #[test]
    fn the_rules_are_one_whole_change_to_the_filter_table() {
        let rules = rules();
        assert_eq!(rules.lines().next(), Some("*filter"));
        assert_eq!(rules.lines().last(), Some("COMMIT"));
        assert!(rules.ends_with('\n'));
        assert_eq!(rules.matches("COMMIT").count(), 1);
    }

    #[test]
    fn every_chain_the_rules_fill_is_declared_so_it_is_emptied_first() {
        let rules = rules();
        let declared: BTreeSet<&str> = rules
            .lines()
            .filter_map(|line| line.strip_prefix(':'))
            .filter_map(|line| line.split_whitespace().next())
            .collect();
        let filled: BTreeSet<&str> = rules
            .lines()
            .filter_map(|line| line.strip_prefix("-A "))
            .filter_map(|line| line.split_whitespace().next())
            .collect();
        assert!(filled.contains(FORWARD));
        assert_eq!(declared, filled);
    }

    #[test]
    fn a_chain_name_fits_what_iptables_takes() {
        for chain in [chain(SHOP), chain(Uuid::max())] {
            assert!(chain.len() <= 28, "{chain}");
        }
        assert_ne!(chain(SHOP), chain(BLOG));
    }

    #[test]
    fn a_project_that_left_this_server_has_its_chain_removed() {
        let gone = chain(Uuid::from_u128(7));
        let listed = format!(
            "-P FORWARD DROP\n-N DOCKER-USER\n-N {FORWARD}\n-N {PROJECTS}\n-N {}\n-N {gone}\n-A {gone} -d 10.0.4.9/32 -j ACCEPT\n",
            chain(SHOP)
        );
        let stale = isolation().stale(&listed);
        assert_eq!(stale, std::slice::from_ref(&gone));
        let arrivals = format!("-N {}\n-N {}\n", arrival(&gone), arrival(&chain(SHOP)));
        assert_eq!(isolation().stale(&arrivals), [arrival(&gone)]);
        let rules = isolation().rules(&stale);
        assert!(rules.contains(&format!(":{gone} - [0:0]\n")));
        assert!(rules.contains(&format!("-X {gone}\n")));
        assert!(!rules.contains(&format!("-X {}\n", chain(SHOP))));
    }

    #[test]
    fn an_address_that_left_or_changed_project_has_its_connections_cut() {
        let before = isolation();
        let mut after = isolation();
        after.local.remove(&SHOP_WEB);
        after.local.insert(BLOG_WEB, SHOP);
        after.local.insert(Ipv4Addr::new(10, 0, 4, 9), BLOG);
        assert_eq!(before.left(&after), [SHOP_WEB, BLOG_WEB]);
    }

    #[test]
    fn nothing_is_cut_while_every_container_keeps_its_project() {
        assert_eq!(isolation().left(&isolation()), Vec::<Ipv4Addr>::new());
    }

    #[test]
    fn rules_from_the_same_facts_are_the_same_text() {
        assert_eq!(isolation().rules(&[]), isolation().rules(&[]));
    }
}
