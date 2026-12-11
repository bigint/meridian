//! Reads servers only, never services, so it stays the same size however many services run.

use std::collections::HashMap;
use uuid::Uuid;

use super::board::Host;
use super::geometry::{distance_km, round1};

const MERGE_WITHIN_KM: f64 = 60.0;

#[derive(Clone, Debug)]
pub struct Site<'a> {
    pub key: Uuid,
    pub lat: f64,
    pub lng: f64,
    pub servers: Vec<&'a Host>,
}

impl Site<'_> {
    pub fn stale(&self) -> bool {
        !self.servers.iter().any(|s| s.reporting && !s.stale)
    }

    pub fn label_value(&self, key: &str) -> &str {
        self.most_common(|s| s.label(key))
    }

    fn region_value(&self) -> &str {
        self.most_common(Host::region)
    }

    fn most_common(&self, of: impl Fn(&Host) -> &str) -> &str {
        let mut counts: Vec<(&str, usize)> = Vec::new();
        for value in self.servers.iter().map(|s| of(s)) {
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

    // Never a server's name: a place is not one server.
    pub fn name(&self) -> &str {
        let city = self.label_value("city");
        if !city.is_empty() {
            return city;
        }
        crate::regions::get(self.region_value()).map_or("", |r| r.city)
    }

    pub fn radius(&self) -> f64 {
        // Precision: a site never holds anywhere near 2^52 servers.
        #[allow(clippy::cast_precision_loss)]
        let n = self.servers.len() as f64;
        round1(4.5 + n.sqrt() * 1.6)
    }
}

#[derive(Clone, Debug)]
pub struct WorldMap<'a> {
    pub sites: Vec<Site<'a>>,
    pub unlocated: Vec<&'a Host>,
}

impl<'a> WorldMap<'a> {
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
