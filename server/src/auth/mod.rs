//! Sign-in: the one user, their sessions behind the `meridian_session`
//! cookie, the first-run setup code, password hashes, the deploy rate
//! limit, and the live grants pages stream with.

pub mod grants;
pub mod keys;
pub mod limiter;
pub mod password;
pub mod sessions;
pub mod users;

use std::sync::Arc;
use std::time::Duration;

use tokio::sync::{Mutex, MutexGuard};

use self::grants::Grants;
pub use self::keys::setup_code;
use self::limiter::Limiter;
pub use self::sessions::{COOKIE, Session};
pub use self::users::{FirstUser, User, UserUpdate, display_name, reset_password};
use crate::form::FieldErrors;
use crate::store::Store;

/// How long a client refused deploys waits: the `Retry-After` of a 429.
pub const DEPLOY_RETRY_AFTER: Duration = Duration::from_mins(1);

#[derive(Debug, thiserror::Error)]
pub enum AuthError {
    /// Any failed sign-in, whatever the cause.
    #[error("auth: invalid credentials")]
    InvalidCredentials,
    /// A user exists, so first run is over.
    #[error("auth: first run is closed")]
    FirstRunClosed,
    /// There is no user yet, so there is no password to reset.
    #[error("auth: there is no user yet")]
    NoUser,
    /// A form with problems, by field.
    #[error(transparent)]
    Invalid(FieldErrors),
    #[error("auth: {0}")]
    Store(&'static str, #[source] sqlx::Error),
    #[error("auth")]
    Password(#[from] password::PasswordError),
}

impl AuthError {
    fn store(what: &'static str) -> impl FnOnce(sqlx::Error) -> Self {
        move |err| Self::Store(what, err)
    }
}

/// The sign-in rules over the store. Cloning it is cheap: clones share the
/// deploy limit and the first-run lock.
#[derive(Clone, Debug)]
pub struct Auth {
    inner: Arc<Inner>,
}

#[derive(Debug)]
struct Inner {
    store: Store,
    setup_code: String,
    https: bool,
    grants: Grants,
    deploys: Limiter,
    // Serializes first-run creation: racing requests cost one hash.
    first_run: Mutex<()>,
}

impl Auth {
    /// The rules for the install whose secret is `secret_key`. `https` makes
    /// the session cookie Secure.
    pub fn new(store: Store, secret_key: &str, https: bool) -> Self {
        Self {
            inner: Arc::new(Inner {
                store,
                setup_code: setup_code(secret_key),
                https,
                grants: Grants::new(secret_key),
                deploys: Limiter::new(10, DEPLOY_RETRY_AFTER),
                first_run: Mutex::new(()),
            }),
        }
    }

    fn store(&self) -> &Store {
        &self.inner.store
    }

    fn https(&self) -> bool {
        self.inner.https
    }

    async fn first_run_lock(&self) -> MutexGuard<'_, ()> {
        self.inner.first_run.lock().await
    }

    /// The code that opens first run.
    pub fn setup_code(&self) -> &str {
        &self.inner.setup_code
    }

    /// The live-grant signer.
    pub fn grants(&self) -> &Grants {
        &self.inner.grants
    }

    /// Deploys, applies and redeploys per client address: 10 a minute.
    pub fn deploys(&self) -> &Limiter {
        &self.inner.deploys
    }
}
