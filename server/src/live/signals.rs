//! Hints every replica hears through Postgres: topics that moved, a Cloudflare kick, build log
//! text, sessions and agent tokens that ended. Each replica acts on them for what it holds. They
//! are hints, not records: one lost costs a refresh, so a listener that lost its connection
//! refreshes everyone it serves.

use std::collections::BTreeSet;
use std::time::Duration;

use meridian_proto::runtime::report;
use serde::{Deserialize, Serialize};
use sqlx::postgres::PgListener;
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;
use uuid::Uuid;

use super::Hub;
use super::topics::Topic;

const CHANNEL: &str = "signals";
/// Postgres refuses a payload of 8000 bytes or more.
const MAX_PAYLOAD: usize = 7000;
/// Escaped as JSON, a byte of build log takes at most 6.
const MAX_BUILD_TEXT: usize = 1000;
const RETRY: Duration = Duration::from_secs(1);

#[derive(Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub(super) enum Signal {
    Topics(Vec<String>),
    /// The leader's Cloudflare pass should run.
    Kick,
    Build {
        from: Uuid,
        deployment: Uuid,
        text: String,
    },
    EndSession {
        from: Uuid,
        session: Uuid,
    },
    EndOtherSessions {
        from: Uuid,
        keep: Uuid,
    },
    Token {
        from: Uuid,
        token: Uuid,
    },
}

impl Hub {
    /// Sent in order by [`Hub::send_signals`].
    pub(super) fn say(&self, signal: &Signal) {
        // Strings and ids only: it always serializes.
        let payload = serde_json::to_string(signal).unwrap_or_default();
        let _ = self.inner.said.send(payload);
    }

    /// Topics to every replica, in as many signals as they need.
    pub(super) fn say_topics(&self, topics: BTreeSet<Topic>) {
        let mut batch = Vec::new();
        let mut size = 0;
        for topic in topics {
            let text = topic.to_string();
            if size + text.len() + 3 > MAX_PAYLOAD {
                self.say(&Signal::Topics(std::mem::take(&mut batch)));
                size = 0;
            }
            size += text.len() + 3;
            batch.push(text);
        }
        if !batch.is_empty() {
            self.say(&Signal::Topics(batch));
        }
    }

    pub(super) fn say_build(&self, deployment: Uuid, text: &str) {
        let mut rest = text;
        while !rest.is_empty() {
            let mut cut = rest.len().min(MAX_BUILD_TEXT);
            while !rest.is_char_boundary(cut) {
                cut -= 1;
            }
            let (part, after) = rest.split_at(cut);
            self.say(&Signal::Build {
                from: self.replica(),
                deployment,
                text: part.to_owned(),
            });
            rest = after;
        }
    }

    /// What can't be sent still reaches this replica.
    pub(super) async fn send_signals(
        &self,
        mut said: mpsc::UnboundedReceiver<String>,
        cancel: CancellationToken,
    ) {
        loop {
            let payload = tokio::select! {
                () = cancel.cancelled() => return,
                payload = said.recv() => match payload {
                    Some(payload) => payload,
                    None => return,
                },
            };
            if let Err(err) = self.store().notify(CHANNEL, &payload).await {
                tracing::warn!(
                    error = report(&err),
                    "live: couldn't signal the other replicas"
                );
                self.heard(&payload);
            }
        }
    }

    fn heard(&self, payload: &str) {
        // A newer replica may say what this one doesn't know.
        let Ok(signal) = serde_json::from_str::<Signal>(payload) else {
            return;
        };
        let me = self.replica();
        match signal {
            Signal::Topics(topics) => self.fan_out(topics.iter().filter_map(|t| Topic::parse(t))),
            Signal::Kick => self.inner.kick.notify_one(),
            Signal::Build {
                from,
                deployment,
                text,
            } if from != me => {
                self.build_log_here(deployment, &text);
            }
            Signal::EndSession { from, session } if from != me => {
                self.close_readers(|s| s == session);
            }
            Signal::EndOtherSessions { from, keep } if from != me => {
                self.close_readers(|s| s != keep);
            }
            Signal::Token { from, token } if from != me => self.refuse_token(token),
            // This replica did it when it said it.
            Signal::Build { .. }
            | Signal::EndSession { .. }
            | Signal::EndOtherSessions { .. }
            | Signal::Token { .. } => {}
        }
    }

    pub(super) async fn listen(&self, cancel: CancellationToken) {
        loop {
            let mut listener = match self.connect().await {
                Ok(listener) => listener,
                Err(err) => {
                    tracing::warn!(error = report(&err), "live: couldn't listen for signals");
                    tokio::select! {
                        () = cancel.cancelled() => return,
                        () = tokio::time::sleep(RETRY) => continue,
                    }
                }
            };
            loop {
                let heard = tokio::select! {
                    () = cancel.cancelled() => return,
                    heard = listener.try_recv() => heard,
                };
                match heard {
                    Ok(Some(notification)) => self.heard(notification.payload()),
                    // Made again: what was sent meanwhile is lost.
                    Ok(None) => self.everyone(),
                    Err(err) => {
                        tracing::warn!(error = report(&err), "live: lost the signals");
                        self.everyone();
                        break;
                    }
                }
            }
        }
    }

    async fn connect(&self) -> Result<PgListener, sqlx::Error> {
        let mut listener = PgListener::connect_with(self.store().read()).await?;
        listener.listen(CHANNEL).await?;
        Ok(listener)
    }
}
