//! `cf-<location>::<region>.<server>::…::<ray>`; taken from a peer only where its forwarding headers count.

use std::sync::Arc;

use arc_swap::ArcSwapOption;
use http::{HeaderName, HeaderValue};

pub const X_MERIDIAN_TRACE: HeaderName = HeaderName::from_static("x-meridian-trace");

const SEPARATOR: &str = "::";
const CLOUDFLARE: &str = "cf-";

const NAME_MAX: usize = 32;

/// This proxy's place in a trace: `<region>.<server>`, or the server alone until it has a region.
#[derive(Debug, Default)]
pub struct Hop(ArcSwapOption<String>);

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
        let hop = match region {
            Some(region) if name.is_empty() => region.to_owned(),
            Some(region) => format!("{region}.{name}"),
            None => name,
        };
        self.0.store((!hop.is_empty()).then(|| Arc::new(hop)));
    }

    pub fn get(&self) -> Option<Arc<String>> {
        self.0.load_full()
    }
}

/// A trace that came through Cloudflare starts with its location and ends with its ray.
#[derive(Debug, Default)]
pub struct Trace {
    cloudflare: Option<(String, String)>,
    nodes: Vec<String>,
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
        if value.is_empty() {
            return Self::default();
        }
        let mut nodes: Vec<String> = value.split(SEPARATOR).map(str::to_owned).collect();
        let cloudflare = match nodes
            .first()
            .and_then(|first| first.strip_prefix(CLOUDFLARE))
        {
            Some(location) if nodes.len() > 1 => {
                let location = location.to_owned();
                let ray = nodes.pop().unwrap_or_default();
                nodes.remove(0);
                Some((location, ray))
            }
            _ => None,
        };
        Self { cloudflare, nodes }
    }

    #[must_use]
    pub fn then(mut self, hop: Option<&str>) -> Self {
        if let Some(hop) = hop {
            self.nodes.push(hop.to_owned());
        }
        self
    }

    pub fn header(&self) -> Option<HeaderValue> {
        let mut parts = Vec::with_capacity(self.nodes.len() + 2);
        if let Some((location, _)) = &self.cloudflare {
            parts.push(format!("{CLOUDFLARE}{location}"));
        }
        parts.extend(self.nodes.iter().cloned());
        if let Some((_, ray)) = &self.cloudflare {
            parts.push(ray.clone());
        }
        if parts.is_empty() {
            return None;
        }
        HeaderValue::from_str(&parts.join(SEPARATOR)).ok()
    }
}
