//! `cf-<location>::<node>::…::<ray>`; taken from a peer only where its forwarding headers count.

use std::sync::Arc;

use arc_swap::ArcSwapOption;
use http::{HeaderName, HeaderValue};

pub const X_MERIDIAN_TRACE: HeaderName = HeaderName::from_static("x-meridian-trace");

const SEPARATOR: &str = "::";
const CLOUDFLARE: &str = "cf-";
const MAX_NODES: usize = 8;
const MAX_HOP: usize = 32;
/// Cloudflare's are 16 hex digits.
const RAYS: std::ops::RangeInclusive<usize> = 16..=64;

#[derive(Debug, Default)]
pub struct Region(ArcSwapOption<String>);

impl Region {
    pub fn new(saved: Option<&str>) -> Self {
        let region = Self::default();
        region.set(saved);
        region
    }

    pub fn set(&self, raw: Option<&str>) {
        let hop = raw.map(hop).filter(|hop| !hop.is_empty());
        self.0.store(hop.map(Arc::new));
    }

    pub fn get(&self) -> Option<Arc<String>> {
        self.0.load_full()
    }
}

#[derive(Debug, Default)]
pub struct Trace {
    cloudflare: String,
    nodes: Vec<String>,
    ray: String,
}

impl Trace {
    pub fn from_cf_ray(value: &str) -> Self {
        let Some((ray, location)) = value.trim().rsplit_once('-') else {
            return Self::default();
        };
        Self {
            cloudflare: hop(location),
            nodes: Vec::new(),
            ray: if is_ray(ray) {
                ray.to_ascii_lowercase()
            } else {
                String::new()
            },
        }
    }

    pub fn parse(value: &str) -> Self {
        let mut parts: Vec<&str> = value.trim().split(SEPARATOR).collect();
        let ray = match parts.last() {
            Some(last) if is_ray(last) => parts.pop().unwrap_or_default(),
            _ => "",
        };
        let cloudflare = match parts
            .first()
            .and_then(|first| first.strip_prefix(CLOUDFLARE))
        {
            Some(location) => {
                parts.remove(0);
                location
            }
            None => "",
        };
        let valid = parts.len() <= MAX_NODES
            && parts.iter().all(|node| is_hop(node))
            && (cloudflare.is_empty() || is_hop(cloudflare));
        if !valid {
            return Self::default();
        }
        Self {
            cloudflare: cloudflare.to_owned(),
            nodes: parts.into_iter().map(str::to_owned).collect(),
            ray: ray.to_owned(),
        }
    }

    #[must_use]
    pub fn then(mut self, region: Option<&str>) -> Self {
        if let Some(region) = region {
            self.nodes.push(region.to_owned());
        }
        self
    }

    pub fn header(&self) -> Option<HeaderValue> {
        let cloudflare =
            (!self.cloudflare.is_empty()).then(|| format!("{CLOUDFLARE}{}", self.cloudflare));
        let parts: Vec<&str> = cloudflare
            .as_deref()
            .into_iter()
            .chain(self.nodes.iter().map(String::as_str))
            .chain((!self.ray.is_empty()).then_some(self.ray.as_str()))
            .collect();
        if parts.is_empty() {
            return None;
        }
        HeaderValue::from_str(&parts.join(SEPARATOR)).ok()
    }
}

fn hop(raw: &str) -> String {
    raw.trim()
        .chars()
        .map(|c| c.to_ascii_lowercase())
        .filter(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == '-')
        .take(MAX_HOP)
        .collect()
}

fn is_hop(hop: &str) -> bool {
    (1..=MAX_HOP).contains(&hop.len())
        && hop
            .chars()
            .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
}

/// Never a dash, unlike a node's name.
fn is_ray(ray: &str) -> bool {
    RAYS.contains(&ray.len()) && ray.chars().all(|c| c.is_ascii_hexdigit())
}
