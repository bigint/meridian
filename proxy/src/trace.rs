//! `cf-<location>::<node>::…::<ray>`; taken from a peer only where its forwarding headers count.

use std::sync::Arc;

use arc_swap::ArcSwapOption;
use http::{HeaderName, HeaderValue};

pub const X_MERIDIAN_TRACE: HeaderName = HeaderName::from_static("x-meridian-trace");

const SEPARATOR: &str = "::";
const CLOUDFLARE: &str = "cf-";

#[derive(Debug, Default)]
pub struct Region(ArcSwapOption<String>);

impl Region {
    pub fn new(saved: Option<&str>) -> Self {
        let region = Self::default();
        region.set(saved);
        region
    }

    pub fn set(&self, region: Option<&str>) {
        self.0
            .store(region.map(|region| Arc::new(region.to_owned())));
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
    pub fn then(mut self, region: Option<&str>) -> Self {
        if let Some(region) = region {
            self.nodes.push(region.to_owned());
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
