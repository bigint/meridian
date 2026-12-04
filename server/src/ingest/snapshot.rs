//! A snapshot as Meridian reads it. Agents in the field must keep working,
//! so the body is read value by value, leniently: what Meridian needs is
//! kept, cut to size, and anything else is ignored. Only a body that isn't
//! JSON, or a snapshot missing what names its server, is refused.

use std::collections::HashMap;
use std::fmt;

use meridian_proto::agent::snapshot::MAX_CONTAINERS;
use serde::Deserialize;
use serde::de::{Deserializer, IgnoredAny, MapAccess, SeqAccess, Visitor};
use serde_json::Value;
use serde_json::value::RawValue;
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;

use crate::servers::Labels;

/// What the agent is told when its body isn't JSON at all.
pub const NOT_JSON: &str = "Body must be JSON";

const MAX_LABELS: usize = 32;
const MAX_INTERVAL: i64 = 86_400;
/// The most of an agent's collect report that is kept, in bytes.
const MAX_COLLECT_BYTES: usize = 8 << 10;
const STATES: [&str; 7] = [
    "created",
    "running",
    "paused",
    "restarting",
    "removing",
    "exited",
    "dead",
];

/// What a container is to Meridian.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Kind {
    App,
    Proxy,
}

impl Kind {
    fn parse(word: &str) -> Option<Self> {
        match word {
            "app" => Some(Self::App),
            "proxy" => Some(Self::Proxy),
            _ => None,
        }
    }

    pub fn as_str(self) -> &'static str {
        match self {
            Self::App => "app",
            Self::Proxy => "proxy",
        }
    }
}

/// One container as kept: never its environment, command or mounts.
#[derive(Clone, Debug)]
pub struct Container {
    pub id: String,
    pub name: String,
    pub image: String,
    pub service: String,
    pub role: String,
    pub version: String,
    pub kind: Kind,
    /// One of Docker's states, or empty.
    pub state: String,
    pub health: String,
    pub started_at: Option<OffsetDateTime>,
    /// The `meridian.deployment` label of an app container.
    pub deployment: Option<i64>,
}

/// What one agent saw on one server at one moment.
#[derive(Clone, Debug, Default)]
pub struct Snapshot {
    pub machine_id: String,
    pub hostname: String,
    pub agent_version: String,
    /// The agent's interval in seconds before jitter, when it sent one from
    /// 1 to a day.
    pub interval: Option<i64>,
    pub truncated: bool,
    /// The first 32 labels, in the order sent.
    pub labels: Vec<(String, String)>,
    pub containers: Vec<Container>,
    /// Free memory in bytes, from the optional host object.
    pub memory_free: Option<i64>,
    /// The agent's report on what it ships, a JSON object as sent.
    pub collect: Option<String>,
    containers_is_list: bool,
    containers_sent: usize,
    labels_is_object: bool,
}

/// The body isn't JSON.
#[derive(Debug, thiserror::Error)]
#[error("snapshot body isn't JSON")]
pub struct NotJson;

impl Snapshot {
    /// Reads a body. JSON that isn't an object reads as an empty snapshot,
    /// which then fails [`Snapshot::problems`].
    pub fn parse(body: &[u8]) -> Result<Self, NotJson> {
        serde_json::from_slice::<&RawValue>(body).map_err(|_| NotJson)?;
        let Ok(top) = serde_json::from_slice::<HashMap<String, &RawValue>>(body) else {
            return Ok(Self {
                labels_is_object: true,
                ..Self::default()
            });
        };
        let value = |key: &str| {
            top.get(key)
                .and_then(|raw| serde_json::from_str::<Value>(raw.get()).ok())
        };
        let text_of = |key: &str| value(key).map_or_else(String::new, |v| text(&v));
        let mut snapshot = Self {
            machine_id: first(&text_of("machine_id"), 128).trim().to_owned(),
            hostname: first(&text_of("hostname"), 255).trim().to_owned(),
            agent_version: first(&text_of("agent_version"), 64).to_owned(),
            truncated: value("truncated") == Some(Value::Bool(true)),
            interval: value("interval_seconds")
                .and_then(|v| v.as_i64())
                .filter(|n| (1..=MAX_INTERVAL).contains(n)),
            labels_is_object: true,
            ..Self::default()
        };

        if let Some(raw) = top.get("labels") {
            match serde_json::from_str::<Pairs>(raw.get()) {
                Ok(Pairs::Object(pairs)) => {
                    snapshot.labels = pairs
                        .into_iter()
                        .take(MAX_LABELS)
                        .map(|(k, v)| (first(&k, 64).to_owned(), first(&text(&v), 128).to_owned()))
                        .collect();
                }
                Ok(Pairs::Null) => {}
                Ok(Pairs::Other) | Err(_) => snapshot.labels_is_object = false,
            }
        }

        if let Some(raw) = top.get("collect")
            && raw.get().len() <= MAX_COLLECT_BYTES
            && serde_json::from_str::<serde_json::Map<String, Value>>(raw.get()).is_ok()
        {
            snapshot.collect = Some(raw.get().to_owned());
        }

        // "host" is optional: agents that send it say how much memory is
        // free, which placement reads.
        if let Some(Ok(Some(host))) = top
            .get("host")
            .map(|raw| serde_json::from_str::<Option<Host>>(raw.get()))
            && let (Some(used), Some(total)) = (host.memory_used, host.memory_total)
            && total > 0
            && (0..=total).contains(&used)
        {
            snapshot.memory_free = Some(total - used);
        }

        if let Some(list) = value("containers") {
            match list {
                Value::Array(items) => {
                    snapshot.containers_is_list = true;
                    snapshot.containers_sent = items.len();
                    snapshot.containers = items
                        .iter()
                        .filter_map(container)
                        .take(MAX_CONTAINERS)
                        .collect();
                }
                // Go agents send a nil list as null.
                Value::Null => snapshot.containers_is_list = true,
                _ => {}
            }
        }
        Ok(snapshot)
    }

    /// Why the snapshot is refused, if it is. The token is checked
    /// separately, against the store.
    pub fn problems(&self) -> Vec<String> {
        let mut problems = Vec::new();
        if self.machine_id.is_empty() {
            problems.push("Machine can't be blank".to_owned());
        }
        if self.hostname.is_empty() {
            problems.push("Hostname can't be blank".to_owned());
        } else if !is_host(&self.hostname) {
            problems.push("Hostname must be a host name".to_owned());
        }
        if !self.containers_is_list {
            problems.push("Containers must be a list".to_owned());
        }
        if self.containers_sent > MAX_CONTAINERS {
            problems.push(format!("Containers has more than {MAX_CONTAINERS}"));
        }
        if !self.labels_is_object {
            problems.push("Labels must be an object".to_owned());
        }
        problems
    }

    /// A label's value, if the agent sent it.
    pub fn label(&self, key: &str) -> Option<&str> {
        self.labels
            .iter()
            .find(|(k, _)| k == key)
            .map(|(_, v)| v.as_str())
    }

    /// The labels as kept: a later key of the same name wins.
    pub fn label_map(&self) -> Labels {
        self.labels.iter().cloned().collect()
    }

    /// The server's place from its `lat` and `lng` labels, when both are
    /// numbers in range.
    pub fn location(&self) -> Option<(f64, f64)> {
        let number = |key| {
            self.label(key)?
                .trim()
                .parse::<f64>()
                .ok()
                .filter(|n| n.is_finite())
        };
        let (lat, lng) = (number("lat")?, number("lng")?);
        ((-90.0..=90.0).contains(&lat) && (-180.0..=180.0).contains(&lng)).then_some((lat, lng))
    }
}

/// A host name a snapshot may report, as a server's name: a DNS name or an
/// IP, starting with a letter or digit, then letters, digits, `.`, `_`, `:`
/// and `-`, 253 at most. No spaces, quotes, brackets or commas.
fn is_host(host: &str) -> bool {
    let bytes = host.as_bytes();
    (1..=253).contains(&bytes.len())
        && bytes[0].is_ascii_alphanumeric()
        && bytes[1..]
            .iter()
            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'.' | b'_' | b':' | b'-'))
}

#[derive(Deserialize)]
struct Host {
    memory_used: Option<i64>,
    memory_total: Option<i64>,
}

fn container(raw: &Value) -> Option<Container> {
    let empty;
    // Go's decoder reads a null list item as an empty object.
    let fields = match raw {
        Value::Object(fields) => fields,
        Value::Null => {
            empty = serde_json::Map::new();
            &empty
        }
        _ => return None,
    };
    let field = |key: &str| fields.get(key).map_or_else(String::new, text);
    let kind = match field("kind").as_str() {
        "" => Kind::App,
        // A kind Meridian no longer keeps, from an older agent.
        word => Kind::parse(word)?,
    };
    let state = field("state");
    let deployment = field("deployment")
        .parse::<i64>()
        .ok()
        .filter(|n| *n > 0 && kind == Kind::App);
    Some(Container {
        id: first(&field("id"), 64).to_owned(),
        name: first(&field("name"), 255).to_owned(),
        image: first(&field("image"), 255).to_owned(),
        service: first(&field("service"), 128).to_owned(),
        role: first(&field("role"), 64).to_owned(),
        version: first(&field("version"), 128).to_owned(),
        kind,
        state: if STATES.contains(&state.as_str()) {
            state
        } else {
            String::new()
        },
        health: first(&field("health"), 16).to_owned(),
        started_at: OffsetDateTime::parse(&field("started_at"), &Rfc3339).ok(),
        deployment,
    })
}

/// A JSON value as text: a string as is, a number in its shortest plain
/// form, `true` or `false`; empty for null, lists and objects, which fails
/// any presence check.
fn text(value: &Value) -> String {
    match value {
        Value::String(s) => s.clone(),
        Value::Bool(b) => b.to_string(),
        Value::Number(n) => match (n.as_i64(), n.as_f64()) {
            (Some(i), _) => i.to_string(),
            (None, Some(f)) => f.to_string(),
            (None, None) => n.to_string(),
        },
        Value::Null | Value::Array(_) | Value::Object(_) => String::new(),
    }
}

/// The first `n` characters (not bytes) of `s`.
fn first(s: &str, n: usize) -> &str {
    s.char_indices().nth(n).map_or(s, |(at, _)| &s[..at])
}

/// A JSON value read as an object's members in the order they were sent,
/// since the first 32 labels are the ones kept. A repeated key keeps its
/// first place and its last value.
enum Pairs {
    Object(Vec<(String, Value)>),
    Null,
    Other,
}

impl<'de> Deserialize<'de> for Pairs {
    fn deserialize<D: Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        deserializer.deserialize_any(PairsVisitor)
    }
}

struct PairsVisitor;

impl<'de> Visitor<'de> for PairsVisitor {
    type Value = Pairs;

    fn expecting(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("any JSON value")
    }

    fn visit_map<A: MapAccess<'de>>(self, mut map: A) -> Result<Pairs, A::Error> {
        let mut pairs: Vec<(String, Value)> = Vec::new();
        let mut seen: HashMap<String, usize> = HashMap::new();
        while let Some((key, value)) = map.next_entry::<String, Value>()? {
            if let Some(&at) = seen.get(&key) {
                pairs[at].1 = value;
            } else {
                seen.insert(key.clone(), pairs.len());
                pairs.push((key, value));
            }
        }
        Ok(Pairs::Object(pairs))
    }

    fn visit_seq<A: SeqAccess<'de>>(self, mut seq: A) -> Result<Pairs, A::Error> {
        while seq.next_element::<IgnoredAny>()?.is_some() {}
        Ok(Pairs::Other)
    }

    fn visit_unit<E>(self) -> Result<Pairs, E> {
        Ok(Pairs::Null)
    }

    fn visit_none<E>(self) -> Result<Pairs, E> {
        Ok(Pairs::Null)
    }

    fn visit_bool<E>(self, _: bool) -> Result<Pairs, E> {
        Ok(Pairs::Other)
    }

    fn visit_i64<E>(self, _: i64) -> Result<Pairs, E> {
        Ok(Pairs::Other)
    }

    fn visit_u64<E>(self, _: u64) -> Result<Pairs, E> {
        Ok(Pairs::Other)
    }

    fn visit_f64<E>(self, _: f64) -> Result<Pairs, E> {
        Ok(Pairs::Other)
    }

    fn visit_str<E>(self, _: &str) -> Result<Pairs, E> {
        Ok(Pairs::Other)
    }
}
