//! `cf:<location> | <region>: <server> > <server> | … | <ray>`, a region written once for its servers in a row;
//! taken from a peer only where its forwarding headers count.

use std::sync::Arc;

use arc_swap::ArcSwapOption;
use http::{HeaderName, HeaderValue};

pub const X_MERIDIAN_TRACE: HeaderName = HeaderName::from_static("x-meridian-trace");

const GROUP: &str = " | ";
const NEXT: &str = " > ";
const CLOUDFLARE: &str = "cf:";

const NAME_MAX: usize = 32;

/// One server a request passed through.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Node {
    region: Option<String>,
    name: String,
}

/// This proxy's place in a trace: its region, if it has one, and its server.
#[derive(Debug, Default)]
pub struct Hop(ArcSwapOption<Node>);

impl Hop {
    pub fn new(region: Option<&str>, name: &str) -> Self {
        let hop = Self::default();
        hop.set(region, name);
        hop
    }

    pub fn set(&self, region: Option<&str>, name: &str) {
        // A name is free text; a header takes only this much of it.
        let name: String = name
            .chars()
            .filter(|c| c.is_ascii_alphanumeric() || *c == '-')
            .map(|c| c.to_ascii_lowercase())
            .take(NAME_MAX)
            .collect();
        let region = region.filter(|r| !r.is_empty()).map(str::to_owned);
        let node = (region.is_some() || !name.is_empty()).then(|| Arc::new(Node { region, name }));
        self.0.store(node);
    }

    pub fn get(&self) -> Option<Arc<Node>> {
        self.0.load_full()
    }
}

/// A trace that came through Cloudflare starts with its location and ends with its ray.
#[derive(Debug, Default)]
pub struct Trace {
    cloudflare: Option<(String, String)>,
    nodes: Vec<Node>,
}

impl Trace {
    /// `<ray>-<location>`.
    pub fn from_cf_ray(value: &str) -> Self {
        Self {
            cloudflare: value
                .rsplit_once('-')
                .map(|(ray, location)| (location.to_ascii_lowercase(), ray.to_ascii_lowercase())),
            nodes: Vec::new(),
        }
    }

    pub fn parse(value: &str) -> Self {
        let mut groups: Vec<&str> = value
            .split(GROUP.trim())
            .map(str::trim)
            .filter(|g| !g.is_empty())
            .collect();
        let cloudflare = match groups
            .first()
            .and_then(|first| first.strip_prefix(CLOUDFLARE))
        {
            Some(location) if groups.len() > 1 => {
                let location = location.trim().to_owned();
                let ray = groups.pop().unwrap_or_default().to_owned();
                groups.remove(0);
                Some((location, ray))
            }
            _ => None,
        };
        let nodes = groups
            .into_iter()
            .flat_map(|group| {
                let (region, names) = match group.split_once(':') {
                    Some((region, names)) => (Some(region.trim().to_owned()), names),
                    None => (None, group),
                };
                names
                    .split(NEXT.trim())
                    .map(|name| Node {
                        region: region.clone(),
                        name: name.trim().to_owned(),
                    })
                    .collect::<Vec<_>>()
            })
            .collect();
        Self { cloudflare, nodes }
    }

    #[must_use]
    pub fn then(mut self, hop: Option<&Node>) -> Self {
        if let Some(hop) = hop {
            self.nodes.push(hop.clone());
        }
        self
    }

    pub fn header(&self) -> Option<HeaderValue> {
        let mut parts = Vec::with_capacity(self.nodes.len() + 2);
        if let Some((location, _)) = &self.cloudflare {
            parts.push(format!("{CLOUDFLARE}{location}"));
        }
        for run in self.nodes.chunk_by(|a, b| a.region == b.region) {
            let names: Vec<&str> = run.iter().map(|n| n.name.as_str()).collect();
            let names = names.join(NEXT);
            parts.push(match &run[0].region {
                Some(region) => format!("{region}: {names}").trim_end().to_owned(),
                None => names,
            });
        }
        if let Some((_, ray)) = &self.cloudflare {
            parts.push(ray.clone());
        }
        if parts.is_empty() {
            return None;
        }
        HeaderValue::from_str(&parts.join(GROUP)).ok()
    }
}
