//! Cloudflare's v4 API, as far as Meridian calls it: zones, tunnels whose
//! configuration Cloudflare keeps, and DNS records. Every answer comes in
//! Cloudflare's envelope (`success`, `errors`, `result`); a refusal becomes
//! [`ApiAnswer`] with Cloudflare's own messages.

use std::collections::BTreeMap;
use std::fmt;

use reqwest::{Method, Response};
use serde::de::{DeserializeOwned, IgnoredAny};
use serde::{Deserialize, Deserializer};
use serde_json::{Value, json};
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;
use url::Url;

use super::{ApiAnswer, CloudflareError, Zone, or_default};

/// Cloudflare's API.
pub(super) const API: &str = "https://api.cloudflare.com/client/v4";
/// The largest answer read; past it the answer is cut and fails to parse.
const MAX_BODY: usize = 4 << 20;
/// How many zones one page asks for.
const ZONES_PAGE: usize = 50;
/// The most zone pages read: 1,000 zones.
const ZONE_PAGES: usize = 20;
/// The most DNS records one zone's listing asks for: Cloudflare's own
/// limit.
const RECORDS_PAGE: usize = 5_000_000;
/// Marks the DNS records Meridian made.
pub const RECORD_COMMENT: &str = "Made by Meridian";

/// Cloudflare's API with one token.
#[derive(Clone)]
pub struct Client {
    token: String,
    http: reqwest::Client,
    api: Url,
}

impl fmt::Debug for Client {
    /// Without the token.
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Client")
            .field("api", &self.api.as_str())
            .finish_non_exhaustive()
    }
}

/// A Cloudflare Tunnel, as its status reads.
#[derive(Clone, Debug, Default, Deserialize)]
pub struct Tunnel {
    #[serde(default, deserialize_with = "or_default")]
    pub id: String,
    #[serde(default, deserialize_with = "or_default")]
    pub name: String,
    /// inactive, healthy, degraded or down.
    #[serde(default, deserialize_with = "or_default")]
    pub status: String,
    #[serde(default, deserialize_with = "or_default")]
    connections: Vec<Connection>,
    #[serde(default)]
    deleted_at: Option<IgnoredAny>,
}

/// One of the connections a connector holds open to Cloudflare's edge; each
/// connector holds several.
#[derive(Clone, Debug, Default, Deserialize)]
struct Connection {
    /// The connector's id: one per cloudflared run, new each time it
    /// starts.
    #[serde(default, deserialize_with = "or_default")]
    client_id: String,
    /// Whether Cloudflare waits for the connector to connect again.
    #[serde(default, deserialize_with = "or_default")]
    is_pending_reconnect: bool,
    /// The address the connector connects from: its node's, as the
    /// internet sees it.
    #[serde(default, deserialize_with = "or_default")]
    origin_ip: String,
    /// When the connection opened; `None` when Cloudflare doesn't say.
    #[serde(default, deserialize_with = "timestamp")]
    opened_at: Option<OffsetDateTime>,
}

/// One connector of the tunnel, as its connections show it.
#[derive(Clone, Debug)]
pub struct Connector<'a> {
    /// Cloudflare's client id for it.
    pub id: &'a str,
    /// The address it connects from; empty when Cloudflare doesn't say.
    pub origin_ip: &'a str,
    /// Whether it holds a connection Cloudflare isn't waiting on.
    pub serving: bool,
    /// When the oldest of its connections opened.
    pub opened_at: Option<OffsetDateTime>,
}

impl Tunnel {
    /// How many connections the nodes' connectors hold open.
    pub fn connections(&self) -> usize {
        self.connections.len()
    }

    /// The connectors that hold a connection, serving or waiting to connect
    /// again, by id.
    pub fn connectors(&self) -> BTreeMap<&str, Connector<'_>> {
        let mut connectors = BTreeMap::new();
        for c in self.connections.iter().filter(|c| !c.client_id.is_empty()) {
            let connector = connectors
                .entry(c.client_id.as_str())
                .or_insert_with(|| Connector {
                    id: &c.client_id,
                    origin_ip: "",
                    serving: false,
                    opened_at: None,
                });
            if connector.origin_ip.is_empty() {
                connector.origin_ip = &c.origin_ip;
            }
            connector.serving |= !c.is_pending_reconnect;
            connector.opened_at = match (connector.opened_at, c.opened_at) {
                (Some(a), Some(b)) => Some(a.min(b)),
                (a, b) => a.or(b),
            };
        }
        connectors
    }

    /// Whether Cloudflare deleted it.
    pub fn deleted(&self) -> bool {
        self.deleted_at.is_some()
    }
}

/// A DNS record.
#[derive(Clone, Debug, Default, Deserialize)]
pub struct Record {
    #[serde(default, deserialize_with = "or_default")]
    pub id: String,
    #[serde(rename = "type", default, deserialize_with = "or_default")]
    pub kind: String,
    #[serde(default, deserialize_with = "or_default")]
    pub name: String,
    #[serde(default, deserialize_with = "or_default")]
    pub content: String,
    #[serde(default, deserialize_with = "or_default")]
    pub comment: String,
    #[serde(default, deserialize_with = "or_default")]
    pub proxied: bool,
}

/// Every answer's wrapper.
#[derive(Deserialize)]
struct Envelope {
    #[serde(default, deserialize_with = "or_default")]
    success: bool,
    #[serde(default, deserialize_with = "or_default")]
    errors: Vec<Problem>,
    #[serde(default)]
    result: Value,
}

#[derive(Deserialize)]
struct Problem {
    #[serde(default, deserialize_with = "or_default")]
    code: i64,
    #[serde(default, deserialize_with = "or_default")]
    message: String,
}

impl Client {
    pub(super) fn new(token: String, http: reqwest::Client, api: Url) -> Self {
        Self { token, http, api }
    }

    /// The API's URL with `segments` added to its path, each escaped.
    fn url(&self, segments: &[&str]) -> Url {
        let mut url = self.api.clone();
        if let Ok(mut path) = url.path_segments_mut() {
            path.pop_if_empty().extend(segments);
        }
        url
    }

    /// Calls `method url` with `body` as JSON, and gives the answer's
    /// result.
    async fn call(
        &self,
        method: Method,
        url: Url,
        body: Option<Value>,
    ) -> Result<Value, CloudflareError> {
        let mut request = self
            .http
            .request(method, url)
            .bearer_auth(&self.token)
            .header(reqwest::header::ACCEPT, "application/json");
        if let Some(body) = body {
            request = request.json(&body);
        }
        // The URL holds no secret; the token is only in a header.
        let response = request.send().await.map_err(CloudflareError::Http)?;
        let status = response.status().as_u16();
        let raw = read_limited(response).await?;
        let Ok(envelope) = serde_json::from_slice::<Envelope>(&raw) else {
            return Err(CloudflareError::Api(ApiAnswer {
                status,
                code: None,
                messages: Vec::new(),
            }));
        };
        if status >= 300 || !envelope.success {
            return Err(CloudflareError::Api(ApiAnswer {
                status,
                code: envelope.errors.first().map(|e| e.code),
                messages: envelope.errors.into_iter().map(|e| e.message).collect(),
            }));
        }
        Ok(envelope.result)
    }

    /// [`Client::call`], reading the result as `T`.
    async fn fetch<T: DeserializeOwned>(
        &self,
        method: Method,
        url: Url,
        body: Option<Value>,
    ) -> Result<T, CloudflareError> {
        let result = self.call(method, url, body).await?;
        serde_json::from_value(result).map_err(CloudflareError::Result)
    }

    /// Every zone the token can see. More than 1,000 is refused rather
    /// than cut: a domain in a zone past the cut would look unserved, and
    /// its record be deleted.
    pub async fn list_zones(&self) -> Result<Vec<Zone>, CloudflareError> {
        let mut all = Vec::new();
        for page in 1..=ZONE_PAGES {
            let mut url = self.url(&["zones"]);
            url.query_pairs_mut()
                .append_pair("page", &page.to_string())
                .append_pair("per_page", &ZONES_PAGE.to_string());
            let zones: Vec<Zone> = self.fetch(Method::GET, url, None).await?;
            let last = zones.len() < ZONES_PAGE;
            all.extend(zones);
            if last {
                return Ok(all);
            }
        }
        Err(CloudflareError::Api(ApiAnswer::refused(format!(
            "the token sees more than {} zones: give it only the zones Meridian serves",
            ZONES_PAGE * ZONE_PAGES
        ))))
    }

    fn tunnels(&self, account: &str, rest: &[&str]) -> Url {
        let mut segments = vec!["accounts", account, "cfd_tunnel"];
        segments.extend_from_slice(rest);
        self.url(&segments)
    }

    /// Makes a tunnel whose configuration Cloudflare keeps, so its
    /// connector needs only the token.
    pub async fn create_tunnel(
        &self,
        account: &str,
        name: &str,
    ) -> Result<Tunnel, CloudflareError> {
        let body = json!({ "name": name, "config_src": "cloudflare" });
        self.fetch(Method::POST, self.tunnels(account, &[]), Some(body))
            .await
    }

    /// The account's tunnel named `name` that isn't deleted, if there is
    /// one.
    pub async fn find_tunnel(
        &self,
        account: &str,
        name: &str,
    ) -> Result<Option<Tunnel>, CloudflareError> {
        let mut url = self.tunnels(account, &[]);
        url.query_pairs_mut()
            .append_pair("is_deleted", "false")
            .append_pair("name", name);
        let tunnels: Vec<Tunnel> = self.fetch(Method::GET, url, None).await?;
        Ok(tunnels.into_iter().find(|t| t.name == name && !t.deleted()))
    }

    /// A tunnel's status and connections.
    pub async fn get_tunnel(&self, account: &str, id: &str) -> Result<Tunnel, CloudflareError> {
        self.fetch(Method::GET, self.tunnels(account, &[id]), None)
            .await
    }

    /// Gives the tunnel a new secret, base64: connectors holding the old
    /// token can't connect again, but keep the connections they hold.
    pub async fn set_tunnel_secret(
        &self,
        account: &str,
        id: &str,
        secret: &str,
    ) -> Result<(), CloudflareError> {
        let body = json!({ "tunnel_secret": secret });
        self.call(Method::PATCH, self.tunnels(account, &[id]), Some(body))
            .await
            .map(drop)
    }

    /// Cuts the connections of one connector, `client_id`; it connects again
    /// only if the token it has still works. One already gone is no error.
    pub async fn drop_connector(
        &self,
        account: &str,
        id: &str,
        client_id: &str,
    ) -> Result<(), CloudflareError> {
        let mut url = self.tunnels(account, &[id, "connections"]);
        url.query_pairs_mut().append_pair("client_id", client_id);
        match self.call(Method::DELETE, url, None).await {
            Err(err) if !err.is_not_found() => Err(err),
            _ => Ok(()),
        }
    }

    /// The token a connector runs the tunnel with.
    pub async fn tunnel_token(&self, account: &str, id: &str) -> Result<String, CloudflareError> {
        self.fetch(Method::GET, self.tunnels(account, &[id, "token"]), None)
            .await
    }

    /// Sends every request the tunnel takes to `origin`, which routes it by
    /// its Host.
    pub async fn configure_tunnel(
        &self,
        account: &str,
        id: &str,
        origin: &str,
    ) -> Result<(), CloudflareError> {
        let body = json!({ "config": { "ingress": [{ "service": origin }] } });
        let url = self.tunnels(account, &[id, "configurations"]);
        self.call(Method::PUT, url, Some(body)).await.map(drop)
    }

    /// Cuts the tunnel's connections, then deletes it. A tunnel already gone
    /// is no error.
    pub async fn delete_tunnel(&self, account: &str, id: &str) -> Result<(), CloudflareError> {
        for url in [
            self.tunnels(account, &[id, "connections"]),
            self.tunnels(account, &[id]),
        ] {
            match self.call(Method::DELETE, url, None).await {
                Err(err) if !err.is_not_found() => return Err(err),
                _ => {}
            }
        }
        Ok(())
    }

    fn records(&self, zone: &str, rest: &[&str]) -> Url {
        let mut segments = vec!["zones", zone, "dns_records"];
        segments.extend_from_slice(rest);
        self.url(&segments)
    }

    /// The zone's records Meridian made.
    pub async fn list_records(&self, zone: &str) -> Result<Vec<Record>, CloudflareError> {
        let mut url = self.records(zone, &[]);
        url.query_pairs_mut()
            .append_pair("comment.exact", RECORD_COMMENT)
            .append_pair("per_page", &RECORDS_PAGE.to_string());
        self.fetch(Method::GET, url, None).await
    }

    /// The zone's record named `name`, of any type, if there is one.
    pub async fn find_record(
        &self,
        zone: &str,
        name: &str,
    ) -> Result<Option<Record>, CloudflareError> {
        let mut url = self.records(zone, &[]);
        url.query_pairs_mut().append_pair("name", name);
        let records: Vec<Record> = self.fetch(Method::GET, url, None).await?;
        Ok(records
            .into_iter()
            .find(|r| r.name.eq_ignore_ascii_case(name)))
    }

    /// Makes, or given its id changes, a proxied CNAME from `name` to
    /// `content`, marked as Meridian's.
    pub async fn put_cname(
        &self,
        zone: &str,
        id: Option<&str>,
        name: &str,
        content: &str,
    ) -> Result<Record, CloudflareError> {
        let body = json!({
            "type": "CNAME",
            "name": name,
            "content": content,
            "proxied": true,
            "ttl": 1,
            "comment": RECORD_COMMENT,
        });
        match id {
            None => {
                self.fetch(Method::POST, self.records(zone, &[]), Some(body))
                    .await
            }
            Some(id) => {
                self.fetch(Method::PATCH, self.records(zone, &[id]), Some(body))
                    .await
            }
        }
    }

    /// Deletes a record; one already gone is no error.
    pub async fn delete_record(&self, zone: &str, id: &str) -> Result<(), CloudflareError> {
        match self
            .call(Method::DELETE, self.records(zone, &[id]), None)
            .await
        {
            Err(err) if !err.is_not_found() => Err(err),
            _ => Ok(()),
        }
    }
}

/// Reads an RFC 3339 time, as Cloudflare sends one; `null`, or one that
/// can't be read, is `None`.
fn timestamp<'de, D>(deserializer: D) -> Result<Option<OffsetDateTime>, D::Error>
where
    D: Deserializer<'de>,
{
    Ok(Option::<String>::deserialize(deserializer)?
        .and_then(|at| OffsetDateTime::parse(&at, &Rfc3339).ok()))
}

/// The answer's body, cut at [`MAX_BODY`].
async fn read_limited(mut response: Response) -> Result<Vec<u8>, CloudflareError> {
    let mut raw = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(CloudflareError::Read)? {
        let room = MAX_BODY - raw.len();
        raw.extend_from_slice(&chunk[..chunk.len().min(room)]);
        if raw.len() == MAX_BODY {
            break;
        }
    }
    Ok(raw)
}
