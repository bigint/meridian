//! `GET /live`: a signed-in browser's stream. The query names what it
//! reads; logs and traffic need a grant from the page's JSON. The page says
//! `renew` every [`RENEW_EVERY`] while it is open, and its leases lapse
//! after [`SILENCE`] without one. The hub pings every [`RENEW_EVERY`], which
//! browsers answer even in a hidden tab, so a stream that hears nothing at
//! all for [`SILENCE`] is a dead connection and is closed.

use axum::extract::ws::{
    Message, WebSocket, WebSocketUpgrade, rejection::WebSocketUpgradeRejection,
};
use axum::extract::{RawQuery, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use bytes::Bytes;
use meridian_proto::agent::line::BACKLOG;
use meridian_proto::runtime::report;
use sqlx::PgPool;
use tokio::sync::watch::{self, error::RecvError};
use tokio::time::Instant;
use uuid::Uuid;

use super::frames::{confirm, to_page};
use super::registry::{Outbox, Reader};
use super::traffic::FLEET;
use super::{Hub, MAX_PLACEMENTS, Placement, RENEW_EVERY, SILENCE, placements_limit, socket};
use crate::api::AppState;
use crate::api::gate::session_token;

/// The largest message a page sends: `renew`.
const MAX_MESSAGE: usize = 1024;

/// What one stream reads.
#[derive(Debug)]
enum Stream {
    /// "Something changed", to refresh the page.
    Refresh,
    /// A deployment's build log.
    Build(Uuid),
    /// A server's live stats.
    Stats(Uuid),
    /// Some containers' logs.
    Logs(Vec<Placement>),
    /// A subject's requests, through its proxies.
    Traffic {
        subject: String,
        proxies: Vec<Placement>,
    },
}

/// Why a stream can't open, answered before the upgrade.
enum Refusal {
    NotFound,
    Forbidden,
    Failed(sqlx::Error),
}

impl IntoResponse for Refusal {
    fn into_response(self) -> Response {
        match self {
            Self::NotFound => socket::plain(StatusCode::NOT_FOUND, "Not found\n"),
            Self::Forbidden => socket::plain(StatusCode::FORBIDDEN, "Forbidden\n"),
            Self::Failed(err) => {
                tracing::error!(error = report(&err), "live: open a stream");
                StatusCode::INTERNAL_SERVER_ERROR.into_response()
            }
        }
    }
}

impl From<sqlx::Error> for Refusal {
    fn from(err: sqlx::Error) -> Self {
        Self::Failed(err)
    }
}

/// `GET /live`.
pub async fn serve(
    State(state): State<AppState>,
    headers: HeaderMap,
    RawQuery(query): RawQuery,
    upgrade: Result<WebSocketUpgrade, WebSocketUpgradeRejection>,
) -> Response {
    let resumed = match session_token(&headers) {
        Some(token) => state.auth.resume_session(token).await,
        None => Ok(None),
    };
    let (session, user) = match resumed {
        Ok(Some(signed_in)) => signed_in,
        Ok(None) => return StatusCode::UNAUTHORIZED.into_response(),
        Err(err) => {
            tracing::error!(
                path = "/live",
                error = report(&err),
                "resume session failed"
            );
            return StatusCode::INTERNAL_SERVER_ERROR.into_response();
        }
    };
    let hub = state.live;
    let stream = match hub
        .stream(query.as_deref().unwrap_or_default(), user.id)
        .await
    {
        Ok(stream) => stream,
        Err(refusal) => return refusal.into_response(),
    };
    let upgrade = match upgrade {
        Ok(upgrade) => upgrade,
        Err(rejection) => return rejection.into_response(),
    };
    let origin = state.config.url.origin().ascii_serialization();
    if let Err(refused) = socket::check_origin(&headers, &origin) {
        return refused;
    }
    let reader = (user.id, session.id);
    upgrade
        .max_message_size(MAX_MESSAGE)
        .max_frame_size(MAX_MESSAGE)
        .on_upgrade(move |ws| hub.view(ws, stream, reader))
}

/// The first value of `key` in a query string.
fn param(query: &str, key: &str) -> Option<String> {
    url::form_urlencoded::parse(query.as_bytes())
        .find(|(k, _)| k == key)
        .map(|(_, v)| v.into_owned())
}

impl Hub {
    /// The stream `query` asks for, if `user` may read it.
    async fn stream(&self, query: &str, user: Uuid) -> Result<Stream, Refusal> {
        let id = |key| param(query, key).and_then(|v| v.parse::<Uuid>().ok());
        let db = self.store().read();
        match param(query, "stream").as_deref() {
            Some("refresh") => Ok(Stream::Refresh),
            Some("build") => {
                // A build's log, to anyone signed in, as the API serves it.
                let id = id("deployment_id").ok_or(Refusal::NotFound)?;
                sqlx::query_scalar::<_, Uuid>("SELECT id FROM deployments WHERE id = $1")
                    .bind(id)
                    .fetch_optional(db)
                    .await?
                    .ok_or(Refusal::NotFound)?;
                Ok(Stream::Build(id))
            }
            Some("stats") => {
                let id = id("server_id").ok_or(Refusal::NotFound)?;
                sqlx::query_scalar::<_, Uuid>(
                    "SELECT id FROM servers WHERE id = $1 AND deleted_at IS NULL",
                )
                .bind(id)
                .fetch_optional(db)
                .await?
                .ok_or(Refusal::NotFound)?;
                Ok(Stream::Stats(id))
            }
            Some("logs") => {
                let subject = self.granted(query, user).ok_or(Refusal::Forbidden)?;
                let ids = match subject.split_first() {
                    Some((kind, ids))
                        if kind == "logs" && !ids.is_empty() && ids.len() <= MAX_PLACEMENTS =>
                    {
                        ids.iter()
                            .map(|id| id.parse::<Uuid>())
                            .collect::<Result<Vec<_>, _>>()
                            .map_err(|_| Refusal::Forbidden)?
                    }
                    _ => return Err(Refusal::Forbidden),
                };
                let placements = placements(db, &ids).await?;
                if placements.is_empty() {
                    return Err(Refusal::NotFound);
                }
                Ok(Stream::Logs(placements))
            }
            Some("traffic") => {
                let subject = match self.granted(query, user).as_deref() {
                    Some([kind, subject]) if kind == "traffic" => subject.clone(),
                    _ => return Err(Refusal::Forbidden),
                };
                let proxies = self.proxies(&subject).await?;
                if proxies.is_empty() {
                    return Err(Refusal::NotFound);
                }
                Ok(Stream::Traffic { subject, proxies })
            }
            _ => Err(Refusal::NotFound),
        }
    }

    /// The subject the query's grant signs for `user`.
    fn granted(&self, query: &str, user: Uuid) -> Option<Vec<String>> {
        let grant = param(query, "grant").unwrap_or_default();
        self.grants().verify(&grant, user, crate::store::now())
    }

    /// The proxies a traffic subject reads: the proxy on every server, the
    /// first [`MAX_PLACEMENTS`] of them, for [`FLEET`]; none for any other.
    pub(super) async fn proxies(&self, subject: &str) -> Result<Vec<Placement>, sqlx::Error> {
        if subject != FLEET {
            return Ok(Vec::new());
        }
        sqlx::query_as::<_, Placement>(
            "SELECT id, server_id, container_id FROM placements WHERE kind = 'proxy'
             ORDER BY server_id, id LIMIT $1",
        )
        .bind(placements_limit())
        .fetch_all(self.store().read())
        .await
    }

    /// Runs one page's stream until it closes, its session ends or the hub
    /// stops.
    async fn view(self, mut ws: WebSocket, stream: Stream, (user, session): (Uuid, Uuid)) {
        let id = self.next_id();
        let (outbox, mut outgoing) = Outbox::new(self.shutdown());
        let mut refreshes = matches!(stream, Stream::Refresh).then(|| self.refreshes());
        self.join(
            id,
            &stream,
            Reader {
                user,
                session,
                outbox: outbox.clone(),
            },
        );
        outbox.send(confirm());
        self.renew(&stream, BACKLOG);

        // `heard` is the page's last renew, which keeps its leases; `read`
        // anything at all, pongs included, which keeps the connection.
        let mut heard = Instant::now();
        let mut read = heard;
        let mut renewals = tokio::time::interval_at(heard + RENEW_EVERY, RENEW_EVERY);
        let closed = outbox.closed().clone();
        loop {
            tokio::select! {
                () = closed.cancelled() => {
                    socket::flush(&mut ws, &mut outgoing).await;
                    break;
                }
                Some(message) = outgoing.recv() => {
                    if !socket::write(&mut ws, Message::Text(message)).await {
                        break;
                    }
                }
                Ok(()) = next_refresh(&mut refreshes) => {
                    if !socket::write(&mut ws, Message::Text(to_page("refresh", true))).await {
                        break;
                    }
                }
                _ = renewals.tick() => {
                    if read.elapsed() >= SILENCE {
                        break;
                    }
                    if heard.elapsed() < SILENCE {
                        self.renew(&stream, 0);
                    }
                    if !socket::write(&mut ws, Message::Ping(Bytes::new())).await {
                        break;
                    }
                }
                received = ws.recv() => {
                    read = Instant::now();
                    match received {
                        Some(Ok(Message::Text(text))) if text.as_str() == "renew" => heard = read,
                        Some(Ok(_)) => {}
                        Some(Err(_)) | None => break,
                    }
                },
            }
        }
        self.leave(id, &stream);
        outbox.close();
    }

    /// Asks the agents to keep streaming what `stream` reads.
    fn renew(&self, stream: &Stream, backlog: u32) {
        match stream {
            Stream::Refresh | Stream::Build(_) => {}
            Stream::Stats(server) => self.watch(*server),
            Stream::Traffic { subject, proxies } => {
                self.watch_traffic(subject, proxies);
                // Live only: traffic drops history.
                for proxy in proxies {
                    self.tail(proxy, 0);
                }
            }
            Stream::Logs(placements) => {
                for placement in placements {
                    self.tail(placement, backlog);
                }
            }
        }
    }

    fn join(&self, id: u64, stream: &Stream, reader: Reader) {
        let mut registry = self.registry();
        match stream {
            Stream::Refresh => {}
            Stream::Build(deployment) => registry.builds.add(*deployment, id, &reader.outbox),
            Stream::Stats(server) => registry.stats.add(*server, id, &reader.outbox),
            Stream::Traffic { subject, .. } => {
                registry.traffic.add(subject.clone(), id, &reader.outbox);
            }
            Stream::Logs(placements) => {
                for placement in placements {
                    registry.logs.add(placement.id, id, &reader.outbox);
                }
            }
        }
        registry.readers.insert(id, reader);
    }

    fn leave(&self, id: u64, stream: &Stream) {
        let mut registry = self.registry();
        registry.readers.remove(&id);
        match stream {
            Stream::Refresh => {}
            Stream::Build(deployment) => registry.builds.remove(deployment, id),
            Stream::Stats(server) => registry.stats.remove(server, id),
            Stream::Traffic { subject, .. } => registry.traffic.remove(subject.as_str(), id),
            Stream::Logs(placements) => {
                for placement in placements {
                    registry.logs.remove(&placement.id, id);
                }
            }
        }
    }
}

/// The next refresh for a refresh stream; never for any other.
async fn next_refresh(refreshes: &mut Option<watch::Receiver<u64>>) -> Result<(), RecvError> {
    match refreshes {
        Some(refreshes) => refreshes.changed().await,
        None => std::future::pending().await,
    }
}

/// The placements with these ids that exist.
async fn placements(db: &PgPool, ids: &[Uuid]) -> Result<Vec<Placement>, sqlx::Error> {
    sqlx::query_as::<_, Placement>(
        "SELECT id, server_id, container_id FROM placements
         WHERE id = ANY($1) ORDER BY id",
    )
    .bind(ids)
    .fetch_all(db)
    .await
}
