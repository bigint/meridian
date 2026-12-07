//! The world map: located servers gathered into sites, one per metro area.
//! It reads servers only, never services, so it stays the same size however
//! many services run on them.

use std::collections::HashMap;
use uuid::Uuid;

use super::board::Host;
use super::geometry::{distance_km, round1};

/// Servers this close to a site's first server join it: one metro area.
const MERGE_WITHIN_KM: f64 = 60.0;

/// Located servers within one metro area.
#[derive(Clone, Debug)]
pub struct Site<'a> {
    /// Its first server's id.
    pub key: Uuid,
    /// Its first server's place, in degrees.
    pub lat: f64,
    pub lng: f64,
    /// By id.
    pub servers: Vec<&'a Host>,
}

impl Site<'_> {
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

    /// What to call it: its city label, else its most common region; blank
    /// when its servers have neither, and the web app names it after the
    /// city nearest it. Never a server's name: a place is not one server.
    pub fn name(&self) -> &str {
        [self.label_value("city"), self.label_value("region")]
            .into_iter()
            .find(|v| !v.is_empty())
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

/// Servers placed on the world.
#[derive(Clone, Debug)]
pub struct WorldMap<'a> {
    /// In the order their first servers' ids come.
    pub sites: Vec<Site<'a>>,
    /// Servers without a location, by name.
    pub unlocated: Vec<&'a Host>,
}

impl<'a> WorldMap<'a> {
    /// Gathers the located servers into sites.
    pub fn new(servers: &'a HashMap<Uuid, Host>) -> Self {
        let mut servers: Vec<&Host> = servers.values().collect();
        servers.sort_by_key(|s| s.id());

        let mut sites: Vec<Site> = Vec::new();
        let mut unlocated = Vec::new();
        for host in servers {
            let (Some(lat), Some(lng)) = (host.server.latitude, host.server.longitude) else {
                unlocated.push(host);
                continue;
            };
            let near = sites.iter_mut().find(|site| {
                let first = &site.servers[0].server;
                let (Some(flat), Some(flng)) = (first.latitude, first.longitude) else {
                    return false;
                };
                distance_km(flat, flng, lat, lng) <= MERGE_WITHIN_KM
            });
            match near {
                Some(site) => site.servers.push(host),
                None => sites.push(Site {
                    key: host.id(),
                    lat,
                    lng,
                    servers: vec![host],
                }),
            }
        }
        unlocated.sort_by(|a, b| a.name().cmp(b.name()));
        Self { sites, unlocated }
    }

    /// Every site: the silent ones first, then by name.
    pub fn places(&self) -> Vec<&Site<'a>> {
        let mut out: Vec<&Site> = self.sites.iter().collect();
        out.sort_by(|a, b| {
            b.stale()
                .cmp(&a.stale())
                .then_with(|| a.name().cmp(b.name()))
        });
        out
    }
}
