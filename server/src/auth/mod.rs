//! Sign-in: the one user, their sessions behind the `meridian_session`
//! cookie, the browsers they have signed in from behind the
//! `meridian_device` cookie, the first-run setup code, password hashes, the
//! sign-in and deploy rate limits, and the live grants pages stream with.

pub mod devices;
pub mod grants;
pub mod keys;
pub mod limiter;
pub mod password;
pub mod sessions;
pub mod users;

use std::sync::Arc;
use std::time::Duration;

use tokio::sync::{Mutex, MutexGuard};

pub use self::devices::{DEVICE_COOKIE, Devices, KnownDevice};
pub use self::grants::Grants;
pub use self::keys::setup_code;
pub use self::limiter::Limiter;
pub use self::sessions::{COOKIE, Session, SessionToken};
pub use self::users::{FirstUser, User, UserUpdate, display_name, reset_password};
use crate::events::EventError;
use crate::form::FieldErrors;
use crate::store::Store;

/// How long a client refused sign-ins waits: the `Retry-After` of a 429.
const SIGN_IN_RETRY_AFTER: Duration = Duration::from_mins(3);
/// The window of the limit on password attempts from all clients together,
/// and the `Retry-After` of a 429 it gives.
const PASSWORD_ATTEMPTS_WINDOW: Duration = Duration::from_mins(15);
/// Password attempts from all clients together in that window. There is one
/// user, so this is one person's budget: far more than anyone mistypes in 15
/// minutes, but under 3,000 guesses a day however many addresses an attacker
/// forges or owns.
const PASSWORD_ATTEMPTS: usize = 30;
/// Sign-in attempts from one known device in [`PASSWORD_ATTEMPTS_WINDOW`].
/// They don't count toward [`PASSWORD_ATTEMPTS`], so this is what bounds
/// guessing with a stolen device cookie.
const DEVICE_ATTEMPTS: usize = 10;
/// Current-password attempts from one session in
/// [`PASSWORD_ATTEMPTS_WINDOW`]. Only someone signed in can make them, so
/// they don't count toward [`PASSWORD_ATTEMPTS`] either, and strangers can't
/// spend them.
const SESSION_ATTEMPTS: usize = 10;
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
    #[error("auth")]
    Event(#[from] EventError),
}

impl AuthError {
    fn store(what: &'static str) -> impl FnOnce(sqlx::Error) -> Self {
        move |err| Self::Store(what, err)
    }
}

/// The sign-in rules over the store. Cloning it is cheap: clones share the
/// limiters and the first-run lock.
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
    devices: Devices,
    sign_ins: Limiter,
    password_attempts: Limiter,
    device_attempts: Limiter,
    session_attempts: Limiter,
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
                devices: Devices::new(secret_key),
                sign_ins: Limiter::new(10, SIGN_IN_RETRY_AFTER),
                password_attempts: Limiter::new(PASSWORD_ATTEMPTS, PASSWORD_ATTEMPTS_WINDOW),
                device_attempts: Limiter::new(DEVICE_ATTEMPTS, PASSWORD_ATTEMPTS_WINDOW),
                session_attempts: Limiter::new(SESSION_ATTEMPTS, PASSWORD_ATTEMPTS_WINDOW),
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

    /// The device-cookie signer.
    fn devices(&self) -> &Devices {
        &self.inner.devices
    }

    /// Counts one sign-in attempt from `client`, or from `device` when it
    /// carries a known device's cookie. A stranger gets at most 10 per
    /// address in 3 minutes and 30 from all strangers together in 15: the
    /// client address can be forged through a node's proxy, so the shared
    /// limit is what bounds guessing. A known device gets 10 of its own in
    /// 15 and is spared both, so strangers spending them, even under the
    /// user's own address, never lock the user out of a browser they have
    /// signed in from before. A refusal carries its `Retry-After`.
    pub fn sign_in_attempt(
        &self,
        client: &str,
        device: Option<&KnownDevice>,
    ) -> Result<(), Duration> {
        if let Some(device) = device {
            return if self.inner.device_attempts.allow(device.limit_key()) {
                Ok(())
            } else {
                Err(PASSWORD_ATTEMPTS_WINDOW)
            };
        }
        if !self.inner.sign_ins.allow(client) {
            return Err(SIGN_IN_RETRY_AFTER);
        }
        // Checked second, so a client already over its own limit doesn't
        // spend everyone's.
        if !self.inner.password_attempts.allow("all") {
            return Err(PASSWORD_ATTEMPTS_WINDOW);
        }
        Ok(())
    }

    /// Counts one current-password attempt in settings from the session
    /// `session_id`: at most 10 in 15 minutes, its own, so nobody else's
    /// attempts can refuse it. A refusal carries its `Retry-After`.
    pub fn current_password_attempt(&self, session_id: i64) -> Result<(), Duration> {
        if self.inner.session_attempts.allow(&session_id.to_string()) {
            Ok(())
        } else {
            Err(PASSWORD_ATTEMPTS_WINDOW)
        }
    }

    /// Deploys, applies and redeploys per client address: 10 a minute.
    pub fn deploys(&self) -> &Limiter {
        &self.inner.deploys
    }
}
