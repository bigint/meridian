use std::collections::HashMap;

use super::*;

const SUBNET: &str = "10.0.4.0/22";
const BRIDGE: &str = "meridian";
const PRIVATE: &str = "tailscale0";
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
const SERVER_ELSEWHERE: Ipv4Addr = Ipv4Addr::new(100, 64, 0, 3);
const THIS_SERVER: Ipv4Addr = Ipv4Addr::new(100, 64, 0, 2);
/// A host on the private network that is no server, such as a laptop or a database.
const DATABASE: Ipv4Addr = Ipv4Addr::new(100, 64, 0, 9);
/// A project with nothing on this server.
const MAIL: Uuid = Uuid::from_u128(0x0190_0000_0000_7000_8000_0000_0000_00c3);
const MAIL_ELSEWHERE: Ipv4Addr = Ipv4Addr::new(10, 0, 8, 4);
/// A container another server started that Meridian doesn't know of yet.
const STARTING_ELSEWHERE: Ipv4Addr = Ipv4Addr::new(10, 0, 8, 9);

fn isolation() -> Isolation {
    Isolation {
        subnet: Some(SUBNET.to_owned()),
        others: BTreeSet::from(["10.0.8.0/22".to_owned(), "10.0.12.0/22".to_owned()]),
        interface: Some(PRIVATE.to_owned()),
        servers: BTreeSet::from([THIS_SERVER, SERVER_ELSEWHERE]),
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
    port: u16,
}

/// A new connection between two of this server's containers.
fn here(from: Ipv4Addr, to: Ipv4Addr) -> Packet {
    Packet {
        from,
        to,
        arrives: BRIDGE,
        leaves: BRIDGE,
        answer: false,
        port: 80,
    }
}

/// A new connection from one of this server's containers to another server's.
fn away(from: Ipv4Addr, to: Ipv4Addr) -> Packet {
    Packet {
        leaves: PRIVATE,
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
    verdict_in(rules, "filter", FORWARD, packet)
}

fn verdict_in(rules: &str, table: &str, from: &str, packet: Packet) -> Verdict {
    let mut chains: HashMap<&str, Vec<Vec<&str>>> = HashMap::new();
    let mut current = "";
    for line in rules.lines() {
        if let Some(name) = line.strip_prefix('*') {
            current = name;
            continue;
        }
        if current != table {
            continue;
        }
        let words: Vec<&str> = line.split_whitespace().collect();
        match words.as_slice() {
            ["-A", chain, rule @ ..] => chains.entry(chain).or_default().push(rule.to_vec()),
            ["-X", chain] => {
                chains.remove(chain);
            }
            _ => {}
        }
    }
    walk(&chains, from, packet).unwrap_or(Verdict::Dockers)
}

fn walk(chains: &HashMap<&str, Vec<Vec<&str>>>, chain: &str, packet: Packet) -> Option<Verdict> {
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
                "-m" => assert!(matches!(value(), "conntrack" | "tcp")),
                "-p" => assert_eq!(value(), "tcp"),
                "--dport" => matches &= value() == packet.port.to_string(),
                "--ctstate" => {
                    assert_eq!(value(), "RELATED,ESTABLISHED");
                    matches &= packet.answer;
                }
                "!" => {
                    assert_eq!(value(), "--ctstate");
                    assert_eq!(value(), "RELATED,ESTABLISHED");
                    matches &= !packet.answer;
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
            "RETURN" => return None,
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
        arrives: PRIVATE,
        ..here(SHOP_DB_ELSEWHERE, SHOP_API)
    };
    assert_eq!(verdict(&rules(), arriving), Verdict::Accept);
}

/// A new connection from another server's container to one of this server's.
fn arriving(from: Ipv4Addr, to: Ipv4Addr) -> Packet {
    Packet {
        arrives: PRIVATE,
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

/// The private network carries what passes between two other servers: this one relays none.
#[test]
fn what_passes_between_two_other_servers_is_not_relayed() {
    let relayed = Packet {
        arrives: PRIVATE,
        leaves: PRIVATE,
        ..here(BLOG_DB_ELSEWHERE, Ipv4Addr::new(10, 0, 12, 2))
    };
    assert_eq!(verdict(&rules(), relayed), Verdict::Drop);
}

#[test]
fn a_host_on_the_private_network_that_is_no_node_does_not_reach_containers() {
    assert_eq!(
        verdict(&rules(), arriving(DATABASE, SHOP_API)),
        Verdict::Drop
    );
}

/// Replies can come back on the private interface, as through an exit node.
#[test]
fn the_answer_from_beyond_the_containers_range_reaches_the_container() {
    let rules = rules();
    for from in [Ipv4Addr::new(1, 1, 1, 1), Ipv4Addr::new(100, 64, 9, 9)] {
        let answer = Packet {
            answer: true,
            ..arriving(from, SHOP_API)
        };
        assert_eq!(verdict(&rules, answer), Verdict::Accept, "{from}");
        assert_eq!(
            verdict_in(&rules, "mangle", FORWARD, answer),
            Verdict::Accept,
            "{from}"
        );
    }
}

#[test]
fn a_host_on_the_private_network_is_left_to_docker() {
    assert_eq!(
        verdict(&rules(), away(SHOP_API, DATABASE)),
        Verdict::Dockers
    );
}

#[test]
fn a_server_alone_names_no_private_network() {
    let alone = Isolation {
        interface: None,
        others: BTreeSet::new(),
        ..isolation()
    };
    let rules = alone.rules(&[]);
    assert!(!rules.contains(" -i "), "{rules}");
    assert_eq!(verdict(&rules, here(SHOP_WEB, SHOP_API)), Verdict::Accept);
    assert_eq!(verdict(&rules, here(SHOP_WEB, BLOG_WEB)), Verdict::Drop);
    assert_eq!(
        verdict(&rules, arriving(SHOP_DB_ELSEWHERE, SHOP_API)),
        Verdict::Drop
    );
}

#[test]
fn an_interface_that_is_not_one_is_never_written_into_a_rule() {
    for name in ["x -j ACCEPT", "a\nb", "..", "", "0123456789abcdef"] {
        let isolation = Isolation {
            interface: Some(name.to_owned()),
            ..isolation()
        };
        let rules = isolation.rules(&[]);
        assert!(!rules.contains(" -i "), "{name:?}: {rules}");
    }
    assert!(interface("tailscale0") && interface("wt0") && interface("enp7s0.100"));
}

/// What reaches a server's own address: the registry has no auth, and hosts run sshd.
fn to_server(packet: Packet) -> Verdict {
    verdict_in(&rules(), "mangle", SERVERS, packet)
}

#[test]
fn a_container_does_not_reach_any_servers_own_address() {
    for server in [THIS_SERVER, SERVER_ELSEWHERE] {
        assert_eq!(to_server(here(SHOP_API, server)), Verdict::Drop, "{server}");
        assert_eq!(
            to_server(arriving(SHOP_DB_ELSEWHERE, server)),
            Verdict::Drop
        );
    }
}

#[test]
fn a_server_reaches_another_servers_own_address() {
    let from_a_server = Packet {
        arrives: PRIVATE,
        ..here(SERVER_ELSEWHERE, THIS_SERVER)
    };
    assert_eq!(to_server(from_a_server), Verdict::Dockers);
}

/// Whether Docker's masquerade is skipped, so the other end sees the container's own address.
fn keeps_address(rules: &str, packet: Packet) -> bool {
    verdict_in(rules, "nat", KEEP, packet) == Verdict::Accept
}

#[test]
fn a_container_keeps_its_address_to_another_nodes_containers() {
    assert!(keeps_address(&rules(), away(SHOP_API, SHOP_DB_ELSEWHERE)));
}

/// A host on the private network routes no container's subnet back: it sees this server.
#[test]
fn a_container_is_masqueraded_to_a_host_on_the_private_network() {
    assert!(!keeps_address(&rules(), away(SHOP_API, DATABASE)));
    let to_the_internet = Packet {
        leaves: "eth0",
        ..here(SHOP_API, Ipv4Addr::new(1, 1, 1, 1))
    };
    assert!(!keeps_address(&rules(), to_the_internet));
}

#[test]
fn a_host_on_the_private_network_reaches_a_servers_own_address() {
    let ssh = Packet {
        port: 22,
        ..arriving(DATABASE, THIS_SERVER)
    };
    assert_eq!(to_server(ssh), Verdict::Dockers);
}

/// The registry has no auth: only servers pull from it.
#[test]
fn only_servers_reach_the_registry() {
    let registry = |from| Packet {
        port: meridian_proto::node::REGISTRY_PORT,
        ..arriving(from, THIS_SERVER)
    };
    let laptop = Ipv4Addr::new(100, 64, 9, 9);
    assert_eq!(to_server(registry(laptop)), Verdict::Drop);
    assert_eq!(to_server(registry(DATABASE)), Verdict::Drop);
    assert_eq!(to_server(registry(SERVER_ELSEWHERE)), Verdict::Dockers);
    let ssh = Packet {
        port: 22,
        ..arriving(laptop, THIS_SERVER)
    };
    assert_eq!(to_server(ssh), Verdict::Dockers);
}

/// Tailscale may accept in `filter` before Docker's chain; `mangle` decides first.
#[test]
fn mangle_decides_what_filter_does_first() {
    let packets = [
        here(SHOP_WEB, SHOP_API),
        here(SHOP_WEB, BLOG_WEB),
        away(SHOP_API, SHOP_DB_ELSEWHERE),
        away(BLOG_WEB, SHOP_DB_ELSEWHERE),
        arriving(SHOP_DB_ELSEWHERE, SHOP_API),
        arriving(BLOG_DB_ELSEWHERE, SHOP_API),
        arriving(MAIL_ELSEWHERE, SHOP_API),
        arriving(STARTING_ELSEWHERE, SHOP_API),
        arriving(DATABASE, SHOP_API),
        arriving(SERVER_ELSEWHERE, SHOP_API),
        arriving(PROXY, SHOP_API),
        away(SHOP_API, DATABASE),
    ];
    let rules = rules();
    for packet in packets {
        assert_eq!(
            verdict_in(&rules, "mangle", FORWARD, packet),
            verdict(&rules, packet),
            "{packet:?}"
        );
    }
    assert_eq!(
        verdict_in(
            &rules,
            "mangle",
            FORWARD,
            arriving(BLOG_DB_ELSEWHERE, SHOP_API)
        ),
        Verdict::Drop
    );
}

#[test]
fn the_answer_from_a_servers_own_address_passes() {
    let answer = Packet {
        answer: true,
        ..here(SHOP_API, SERVER_ELSEWHERE)
    };
    assert_eq!(to_server(answer), Verdict::Dockers);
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
        arrives: PRIVATE,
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
fn a_private_address_beyond_the_containers_is_left_to_docker() {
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
fn the_rules_are_one_whole_change_to_each_table() {
    let rules = rules();
    assert_eq!(rules.lines().next(), Some("*mangle"));
    assert_eq!(rules.lines().last(), Some("COMMIT"));
    assert!(rules.ends_with('\n'));
    assert_eq!(rules.matches("COMMIT").count(), 3);
    assert_eq!(rules.matches("*mangle\n").count(), 1);
    assert_eq!(rules.matches("*nat\n").count(), 1);
    assert_eq!(rules.matches("*filter\n").count(), 1);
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
    assert!(filled.contains(SERVERS));
    assert!(filled.contains(KEEP));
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
