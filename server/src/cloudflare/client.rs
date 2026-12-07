use std::collections::BTreeMap;
use std::fmt;

use reqwest::{Method, Response};
use serde::Deserialize;
use serde::de::{DeserializeOwned, IgnoredAny};
use serde_json::{Value, json};
use url::Url;

use super::{ApiAnswer, CloudflareError, Zone, or_default};

const API: &str = "https://api.cloudflare.com/client/v4";
const MAX_BODY: usize = 4 << 20;
const ZONES_PAGE: usize = 50;
const ZONE_PAGES: usize = 20;
/// Cloudflare's own limit.
const RECORDS_PAGE: usize = 5_000_000;
pub const RECORD_COMMENT: &str = "Made by Meridian";

#[derive(Clone)]
pub struct Client {
    token: String,
    http: reqwest::Client,
}

impl fmt::Debug for Client {
    /// Without the token.
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Client").finish_non_exhaustive()
    }
}

#[derive(Clone, Debug, Default, Deserialize)]
pub struct Tunnel {
    #[serde(default, deserialize_with = "or_default")]
    pub id: String,
    #[serde(default, deserialize_with = "or_default")]
    pub name: String,
    #[serde(default, deserialize_with = "or_default")]
    pub status: String,
    #[serde(default, deserialize_with = "or_default")]
    connections: Vec<Connection>,
    #[serde(default)]
    deleted_at: Option<IgnoredAny>,
}

#[derive(Clone, Debug, Default, Deserialize)]
struct Connection {
    /// One per cloudflared run, new each time it starts.
    #[serde(default, deserialize_with = "or_default")]
    client_id: String,
    #[serde(default, deserialize_with = "or_default")]
    is_pending_reconnect: bool,
}

impl Tunnel {
    pub fn connections(&self) -> usize {
        self.connections.len()
    }

    pub fn connectors(&self) -> BTreeMap<&str, bool> {
        let mut connectors = BTreeMap::new();
        for c in self.connections.iter().filter(|c| !c.client_id.is_empty()) {
            *connectors.entry(c.client_id.as_str()).or_default() |= !c.is_pending_reconnect;
        }
        connectors
    }

    pub fn deleted(&self) -> bool {
        self.deleted_at.is_some()
    }
}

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
    pub(super) fn new(token: String, http: reqwest::Client) -> Self {
        Self { token, http }
    }

    fn url(segments: &[&str]) -> Url {
        let mut url = Url::parse(API).expect("API is a URL");
        url.path_segments_mut()
            .expect("API can have paths under it")
            .pop_if_empty()
            .extend(segments);
        url
    }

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

    async fn fetch<T: DeserializeOwned>(
        &self,
        method: Method,
        url: Url,
        body: Option<Value>,
    ) -> Result<T, CloudflareError> {
        let result = self.call(method, url, body).await?;
        serde_json::from_value(result).map_err(CloudflareError::Result)
    }

    /// More than 1,000 zones is refused, not cut: a domain past the cut would look unserved and lose its record.
    pub async fn list_zones(&self) -> Result<Vec<Zone>, CloudflareError> {
        let mut all = Vec::new();
        for page in 1..=ZONE_PAGES {
            let mut url = Self::url(&["zones"]);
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

    fn tunnels(account: &str, rest: &[&str]) -> Url {
        let mut segments = vec!["accounts", account, "cfd_tunnel"];
        segments.extend_from_slice(rest);
        Self::url(&segments)
    }

    /// Cloudflare keeps its configuration, so the connector needs only the token.
    pub async fn create_tunnel(
        &self,
        account: &str,
        name: &str,
    ) -> Result<Tunnel, CloudflareError> {
        let body = json!({ "name": name, "config_src": "cloudflare" });
        self.fetch(Method::POST, Self::tunnels(account, &[]), Some(body))
            .await
    }

    pub async fn find_tunnel(
        &self,
        account: &str,
        name: &str,
    ) -> Result<Option<Tunnel>, CloudflareError> {
        let mut url = Self::tunnels(account, &[]);
        url.query_pairs_mut()
            .append_pair("is_deleted", "false")
            .append_pair("name", name);
        let tunnels: Vec<Tunnel> = self.fetch(Method::GET, url, None).await?;
        Ok(tunnels.into_iter().find(|t| t.name == name && !t.deleted()))
    }

    pub async fn get_tunnel(&self, account: &str, id: &str) -> Result<Tunnel, CloudflareError> {
        self.fetch(Method::GET, Self::tunnels(account, &[id]), None)
            .await
    }

    /// Old-token connectors can't connect again but keep the connections they hold.
    pub async fn set_tunnel_secret(
        &self,
        account: &str,
        id: &str,
        secret: &str,
    ) -> Result<(), CloudflareError> {
        let body = json!({ "tunnel_secret": secret });
        self.call(Method::PATCH, Self::tunnels(account, &[id]), Some(body))
            .await
            .map(drop)
    }

    /// It reconnects only if its token still works.
    pub async fn drop_connector(
        &self,
        account: &str,
        id: &str,
        client_id: &str,
    ) -> Result<(), CloudflareError> {
        let mut url = Self::tunnels(account, &[id, "connections"]);
        url.query_pairs_mut().append_pair("client_id", client_id);
        match self.call(Method::DELETE, url, None).await {
            Err(err) if !err.is_not_found() => Err(err),
            _ => Ok(()),
        }
    }

    pub async fn tunnel_token(&self, account: &str, id: &str) -> Result<String, CloudflareError> {
        self.fetch(Method::GET, Self::tunnels(account, &[id, "token"]), None)
            .await
    }

    pub async fn configure_tunnel(
        &self,
        account: &str,
        id: &str,
        origin: &str,
    ) -> Result<(), CloudflareError> {
        let body = json!({ "config": { "ingress": [{ "service": origin }] } });
        let url = Self::tunnels(account, &[id, "configurations"]);
        self.call(Method::PUT, url, Some(body)).await.map(drop)
    }

    pub async fn delete_tunnel(&self, account: &str, id: &str) -> Result<(), CloudflareError> {
        for url in [
            Self::tunnels(account, &[id, "connections"]),
            Self::tunnels(account, &[id]),
        ] {
            match self.call(Method::DELETE, url, None).await {
                Err(err) if !err.is_not_found() => return Err(err),
                _ => {}
            }
        }
        Ok(())
    }

    fn records(zone: &str, rest: &[&str]) -> Url {
        let mut segments = vec!["zones", zone, "dns_records"];
        segments.extend_from_slice(rest);
        Self::url(&segments)
    }

    pub async fn list_records(&self, zone: &str) -> Result<Vec<Record>, CloudflareError> {
        let mut url = Self::records(zone, &[]);
        url.query_pairs_mut()
            .append_pair("comment.exact", RECORD_COMMENT)
            .append_pair("per_page", &RECORDS_PAGE.to_string());
        self.fetch(Method::GET, url, None).await
    }

    pub async fn find_record(
        &self,
        zone: &str,
        name: &str,
    ) -> Result<Option<Record>, CloudflareError> {
        let mut url = Self::records(zone, &[]);
        url.query_pairs_mut().append_pair("name", name);
        let records: Vec<Record> = self.fetch(Method::GET, url, None).await?;
        Ok(records
            .into_iter()
            .find(|r| r.name.eq_ignore_ascii_case(name)))
    }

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
                self.fetch(Method::POST, Self::records(zone, &[]), Some(body))
                    .await
            }
            Some(id) => {
                self.fetch(Method::PATCH, Self::records(zone, &[id]), Some(body))
                    .await
            }
        }
    }

    pub async fn delete_record(&self, zone: &str, id: &str) -> Result<(), CloudflareError> {
        match self
            .call(Method::DELETE, Self::records(zone, &[id]), None)
            .await
        {
            Err(err) if !err.is_not_found() => Err(err),
            _ => Ok(()),
        }
    }
}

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
