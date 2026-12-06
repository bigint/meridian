//! `X-Meridian-Trace`: where a request went on its way to the copy that
//! served it, its parts joined by `::`, such as
//! `cf-lhr::edge-blr-01::edge-sin-01::8f2a1b3c4d5e6f70`. First the Cloudflare
//! location that took the visitor's connection, from `CF-Ray`, as `cf-` and
//! its code; then the region of each node's proxy it passed, the last one the
//! node that served it; last the ray, Cloudflare's id for the request. A
//! request that came past no Cloudflare has neither, only its nodes.
//!
//! The proxy sets it on the request it sends on, for the app and for another
//! node's proxy to add itself to, and on the response, which the proxy that
//! served the request stamps and the one that sent it on passes back. A
//! trace is taken from a peer only where its forwarding headers count:
//! `CF-Ray` from the tunnel connector, a trace from another node's proxy.

use std::sync::Arc;

use arc_swap::ArcSwapOption;
use http::{HeaderName, HeaderValue};

pub const X_MERIDIAN_TRACE: HeaderName = HeaderName::from_static("x-meridian-trace");

/// What joins a trace's parts.
const SEPARATOR: &str = "::";
/// What the Cloudflare location's part starts with.
const CLOUDFLARE: &str = "cf-";
/// The most nodes a trace taken from a peer may have.
const MAX_NODES: usize = 8;
/// The longest hop, region or Cloudflare location.
const MAX_HOP: usize = 32;
/// A ray's length: Cloudflare's are 16 hex digits.
const RAYS: std::ops::RangeInclusive<usize> = 16..=64;

/// This node's region, as meridian-node last set it: its own hop in every
/// trace. None until set, when the proxy adds no hop of its own.
#[derive(Debug, Default)]
pub struct Region(ArcSwapOption<String>);

impl Region {
    /// The region as saved.
    pub fn new(saved: Option<&str>) -> Self {
        let region = Self::default();
        region.set(saved);
        region
    }

    /// Replaces the region with `raw`, made a hop: lowercase letters,
    /// digits and dashes, the rest dropped. One with none of them is none.
    pub fn set(&self, raw: Option<&str>) {
        let hop = raw.map(hop).filter(|hop| !hop.is_empty());
        self.0.store(hop.map(Arc::new));
    }

    pub fn get(&self) -> Option<Arc<String>> {
        self.0.load_full()
    }
}

/// A trace so far.
#[derive(Debug, Default)]
pub struct Trace {
    /// The Cloudflare location's code, lowercase; empty past no Cloudflare.
    cloudflare: String,
    nodes: Vec<String>,
    ray: String,
}

impl Trace {
    /// The trace Cloudflare starts, from its `CF-Ray`, `<ray>-<location>`.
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

    /// The trace another node's proxy sent; empty when it isn't one.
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

    /// This trace with `region` as its next node; as it is when `region` is
    /// empty.
    #[must_use]
    pub fn then(mut self, region: Option<&str>) -> Self {
        if let Some(region) = region {
            self.nodes.push(region.to_owned());
        }
        self
    }

    /// The header's value: `cf-<location>::<node>::…::<ray>`, each part
    /// there when known; `None` for an empty trace.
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

/// `raw` as a hop: lowercase, only letters, digits and dashes, at most
/// [`MAX_HOP`] long.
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

/// Whether `ray` is a ray: hex digits, never a dash, unlike a node's name.
fn is_ray(ray: &str) -> bool {
    RAYS.contains(&ray.len()) && ray.chars().all(|c| c.is_ascii_hexdigit())
}
