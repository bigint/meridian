//! GitHub as Meridian uses it: one GitHub App, made from Meridian's
//! manifest in Settings and installed on the accounts whose repositories
//! services build. Its private key and webhook secret are sealed as the
//! global secrets `github_app_key` and `github_webhook_secret`.
//!
//! Pushes aren't polled: GitHub sends them to `POST /hooks/github`
//! ([`routes`]), signed, and each queues a deployment for the services on
//! the pushed branch, unless the commit says `[skip ci]`, changes no file a
//! service's watch paths name, or auto-deploy is paused. What GitHub
//! couldn't deliver it sends again when asked ([`redeliver_missed`], at
//! start and hourly). A poll of its own pins each image service's tag to
//! its digest, and deploys when that moved ([`poll_images`]).
//!
//! Interface others use: the `api::github` endpoints make, keep and forget
//! the App ([`app`]), [`use_app`] points the process's client at it.

pub mod app;
mod heads;
mod poll;
mod push;
mod receive;
mod redeliver;

pub use self::app::use_app;
pub use self::poll::{POLL_INTERVAL, poll_images};
pub use self::receive::routes;
pub use self::redeliver::{REDELIVER_EVERY, redeliver_missed};
