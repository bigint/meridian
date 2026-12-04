//! The world map: the board's located servers gathered into sites (one per
//! metro area), and links between sites that run the same apps.

use std::collections::HashMap;

use super::board::{Board, Cell, Host};
use super::geometry::{distance_km, map_point, round1};
use super::state::{State, worst};

/// Servers this close to a site's first server join it: one metro area.
const MERGE_WITHIN_KM: f64 = 60.0;

/// Located servers within one metro area.
#[derive(Clone, Debug)]
pub struct Site<'a> {
    /// Its first server's id.
    pub key: i64,
    pub x: f64,
    pub y: f64,
    /// By id.
    pub servers: Vec<&'a Host>,
    pub cells: Vec<&'a Cell>,
    /// A deploy is going out to an app on one of its servers.
    pub deploying: bool,
}

impl Site<'_> {
    /// The worst of its cells; else in sync when any server reports, and
    /// unknown when none does.
    pub fn state(&self) -> State {
        worst(self.cells.iter().map(|c| c.state)).unwrap_or(
            if self.servers.iter().any(|s| s.reporting) {
                State::InSync
            } else {
                State::Unknown
            },
        )
    }

    /// Whether no server there is reporting fresh.
    pub fn stale(&self) -> bool {
        !self.servers.iter().any(|s| s.reporting && !s.stale)
    }

    /// The value most of its servers have for a label; on a tie the one seen
    /// first; blank when none has it.
    pub fn label_value(&self, key: &str) -> &str {
        let mut counts: Vec<(&str, usize)> = Vec::new();
        for value in self.servers.iter().map(|s| s.label(key)) {
            if value.is_empty() {
                continue;
            }
            match counts.iter_mut().find(|(v, _)| *v == value) {
                Some((_, n)) => *n += 1,
                None => counts.push((value, 1)),
            }
        }
        let mut best = ("", 0);
        for (value, n) in counts {
            if n > best.1 {
                best = (value, n);
            }
        }
        best.0
    }

    /// What to call it: a city label reads best, then the most common
    /// region, then its first server.
    pub fn name(&self) -> &str {
        [self.label_value("city"), self.label_value("region")]
            .into_iter()
            .find(|v| !v.is_empty())
            .or_else(|| self.servers.first().map(|s| s.server.short_name()))
            .unwrap_or_default()
    }

    /// Its dot's radius, which grows with its servers.
    pub fn radius(&self) -> f64 {
        // Precision: a site never holds anywhere near 2^52 servers.
        #[allow(clippy::cast_precision_loss)]
        let n = self.servers.len() as f64;
        round1(4.5 + n.sqrt() * 1.6)
    }
}

/// Two sites that run the same apps.
#[derive(Clone, Debug)]
pub struct Link {
    /// Indexes into [`WorldMap::sites`]; `from` has the lower key.
    pub from: usize,
    pub to: usize,
    /// App ids, in the order they joined the link.
    pub apps: Vec<i64>,
}

/// The board's servers placed on the world.
#[derive(Clone, Debug)]
pub struct WorldMap<'a> {
    pub board: &'a Board,
    /// In the order their first servers' ids come.
    pub sites: Vec<Site<'a>>,
    pub links: Vec<Link>,
    /// Servers without a location, by name.
    pub unlocated: Vec<&'a Host>,
}

impl<'a> WorldMap<'a> {
    /// Gathers the board's located servers into sites and links them.
    pub fn new(board: &'a Board) -> Self {
        let mut servers: Vec<&Host> = board.servers.values().collect();
        servers.sort_by_key(|s| s.id());
        let mut cells_of: HashMap<i64, Vec<&Cell>> = HashMap::new();
        for cell in board.all_cells() {
            cells_of.entry(cell.server_id).or_default().push(cell);
        }

        let mut sites: Vec<Site> = Vec::new();
        let mut unlocated = Vec::new();
        // Server id to its site's index.
        let mut site_of: HashMap<i64, usize> = HashMap::new();
        for host in servers {
            let (Some(lat), Some(lng)) = (host.server.latitude, host.server.longitude) else {
                unlocated.push(host);
                continue;
            };
            let near = sites.iter().position(|site| {
                let first = &site.servers[0].server;
                let (Some(flat), Some(flng)) = (first.latitude, first.longitude) else {
                    return false;
                };
                distance_km(flat, flng, lat, lng) <= MERGE_WITHIN_KM
            });
            let index = near.unwrap_or_else(|| {
                let (x, y) = map_point(lat, lng);
                sites.push(Site {
                    key: host.id(),
                    x,
                    y,
                    servers: Vec::new(),
                    cells: Vec::new(),
                    deploying: false,
                });
                sites.len() - 1
            });
            let site = &mut sites[index];
            site.servers.push(host);
            site.cells
                .extend(cells_of.get(&host.id()).into_iter().flatten().copied());
            site_of.insert(host.id(), index);
        }
        unlocated.sort_by(|a, b| a.name().cmp(b.name()));

        // A deploy going out lights the sites of every server its app is on.
        for cell in board.all_cells() {
            if board.deploying.contains(&cell.app_id)
                && let Some(&i) = site_of.get(&cell.server_id)
            {
                sites[i].deploying = true;
            }
        }

        let links = link(board, &sites, &site_of);
        Self {
            board,
            sites,
            links,
            unlocated,
        }
    }

    /// Every site: those that need attention first, then those being
    /// deployed to, then by name.
    pub fn places(&self) -> Vec<&Site<'a>> {
        let mut out: Vec<&Site> = self.sites.iter().collect();
        out.sort_by(|a, b| {
            a.state()
                .attention_rank()
                .cmp(&b.state().attention_rank())
                .then(b.deploying.cmp(&a.deploying))
                .then_with(|| a.name().cmp(b.name()))
        });
        out
    }
}

/// One link per pair of sites that share apps. Each app joins its sites in
/// a chain from west to east, so a twenty-site app draws nineteen lines, not
/// a hundred and ninety. Stray cells don't count: Meridian didn't put them
/// there.
fn link(board: &Board, sites: &[Site], site_of: &HashMap<i64, usize>) -> Vec<Link> {
    let mut by_app: Vec<(i64, Vec<usize>)> = Vec::new();
    for cell in board.all_cells() {
        if cell.state == State::Stray {
            continue;
        }
        let Some(&site) = site_of.get(&cell.server_id) else {
            continue;
        };
        let at = find_or_push(
            &mut by_app,
            |(id, _)| *id == cell.app_id,
            || (cell.app_id, Vec::new()),
        );
        let app_sites = &mut by_app[at].1;
        if !app_sites.contains(&site) {
            app_sites.push(site);
        }
    }

    let mut links: Vec<Link> = Vec::new();
    for (app, mut app_sites) in by_app {
        app_sites.sort_by(|a, b| sites[*a].x.total_cmp(&sites[*b].x));
        for pair in app_sites.windows(2) {
            let (mut from, mut to) = (pair[0], pair[1]);
            if sites[from].key > sites[to].key {
                (from, to) = (to, from);
            }
            let at = find_or_push(
                &mut links,
                |l| l.from == from && l.to == to,
                || Link {
                    from,
                    to,
                    apps: Vec::new(),
                },
            );
            if !links[at].apps.contains(&app) {
                links[at].apps.push(app);
            }
        }
    }
    links
}

/// The index of the first item `found` picks, after pushing `new()` when
/// none does. The lists are small, and their order is the order things were
/// first seen in.
fn find_or_push<T>(
    list: &mut Vec<T>,
    found: impl Fn(&T) -> bool,
    new: impl FnOnce() -> T,
) -> usize {
    if let Some(at) = list.iter().position(found) {
        return at;
    }
    list.push(new());
    list.len() - 1
}
