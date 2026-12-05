//! `X-Meridian-Trace`: where a request went on its way to the copy that
//! served it, such as `lhr>blr>sgp;ray=8f2a1b3c4d5e6f70`. The first hop is
//! the Cloudflare location that took the visitor's connection, from
//! `CF-Ray`; then the region of each node's proxy it passed, the last one
//! the node that served it; then the ray, Cloudflare's id for the request.
//!
//! The proxy sets it on the request it sends on, for the app and for another
//! node's proxy to add itself to, and on the response, which the proxy that
//! served the request stamps and the one that sent it on passes back. A
//! trace is taken from a peer only where its forwarding headers count:
//! `CF-Ray` from the tunnel connector, a trace from another node's proxy.

use std::sync::Arc;

use arc_swap::ArcSwap;
use http::{HeaderName, HeaderValue};

pub const X_MERIDIAN_TRACE: HeaderName = HeaderName::from_static("x-meridian-trace");

/// The most hops a trace taken from a peer may have.
const MAX_HOPS: usize = 8;
/// The longest hop, region or Cloudflare location.
const MAX_HOP: usize = 32;
/// The longest ray.
const MAX_RAY: usize = 64;

/// This node's region, as meridian-node last set it: its own hop in every
/// trace. Empty until set, when the proxy adds no hop of its own.
#[derive(Debug, Default)]
pub struct Region(ArcSwap<String>);

impl Region {
    /// The region as saved.
    pub fn new(saved: &str) -> Self {
        let region = Self::default();
        region.set(saved);
        region
    }

    /// Replaces the region with `raw`, made a hop: lowercase letters,
    /// digits and dashes, the rest dropped.
    pub fn set(&self, raw: &str) {
        self.0.store(Arc::new(hop(raw)));
    }

    pub fn get(&self) -> Arc<String> {
        self.0.load_full()
    }
}

/// A trace so far.
#[derive(Debug, Default)]
pub struct Trace {
    hops: Vec<String>,
    ray: String,
}

impl Trace {
    /// The trace Cloudflare starts, from its `CF-Ray`, `<ray>-<location>`:
    /// the location the only hop.
    pub fn from_cf_ray(value: &str) -> Self {
        let Some((ray, location)) = value.trim().rsplit_once('-') else {
            return Self::default();
        };
        let location = hop(location);
        Self {
            hops: (!location.is_empty())
                .then_some(location)
                .into_iter()
                .collect(),
            ray: if valid_ray(ray) {
                ray.to_ascii_lowercase()
            } else {
                String::new()
            },
        }
    }

    /// The trace another node's proxy sent; empty when it isn't one.
    pub fn parse(value: &str) -> Self {
        let (hops, ray) = match value.trim().split_once(';') {
            Some((hops, rest)) => (hops, rest.trim().strip_prefix("ray=").unwrap_or_default()),
            None => (value.trim(), ""),
        };
        let hops: Vec<String> = hops
            .split('>')
            .filter(|hop| !hop.is_empty())
            .map(str::to_owned)
            .collect();
        if hops.len() > MAX_HOPS || !hops.iter().all(|h| valid_hop(h)) || !valid_ray(ray) {
            return Self::default();
        }
        Self {
            hops,
            ray: ray.to_owned(),
        }
    }

    /// This trace with `region` as its next hop; as it is when `region` is
    /// empty.
    #[must_use]
    pub fn then(mut self, region: &str) -> Self {
        if !region.is_empty() {
            self.hops.push(region.to_owned());
        }
        self
    }

    /// The header's value: `<hop>>…;ray=<ray>`, without the ray when there
    /// is none; `None` for an empty trace.
    pub fn header(&self) -> Option<HeaderValue> {
        let mut value = self.hops.join(">");
        if !self.ray.is_empty() {
            if !value.is_empty() {
                value.push(';');
            }
            value.push_str("ray=");
            value.push_str(&self.ray);
        }
        if value.is_empty() {
            return None;
        }
        HeaderValue::from_str(&value).ok()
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

fn valid_hop(hop: &str) -> bool {
    (1..=MAX_HOP).contains(&hop.len())
        && hop
            .chars()
            .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
}

/// Whether `ray` is a ray, hex digits, or empty.
fn valid_ray(ray: &str) -> bool {
    ray.len() <= MAX_RAY && ray.chars().all(|c| c.is_ascii_hexdigit())
}
