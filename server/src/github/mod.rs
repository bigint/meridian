//! GitHub as Meridian uses it. Pushes are noticed by polling each
//! repository service's branch head every minute (a scheduler task) and
//! queueing a deployment for a new commit, unless it says `[skip ci]`,
//! changes no file the service's watch paths name, or auto-deploy is
//! paused. A poll of its own pins each image service's tag to its digest,
//! and deploys when that moved. The token kept in Settings is sealed as the global
//! secret `github_token`, and wins over `GITHUB_PAT`.
//!
//! Interface others use (the integrations endpoints, owned by
//! server-cloudflare, set and clear the token): [`check_token`],
//! [`save_token`], [`delete_token`], [`token_from`] and [`use_github`].

mod poll;
mod token;

pub use self::poll::{POLL_INTERVAL, poll_images, poll_repos};
pub use self::token::{TokenFrom, check_token, delete_token, save_token, token_from, use_github};
