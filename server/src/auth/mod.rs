pub mod grants;
pub mod keys;
pub mod password;
pub mod sessions;
pub mod throttle;
pub mod users;

use std::sync::Arc;

use tokio::sync::{Mutex, MutexGuard};

use self::grants::Grants;
pub use self::keys::setup_code;
pub use self::sessions::{COOKIE, Session};
pub use self::users::{FirstUser, User, UserUpdate, display_name, reset_password};
use crate::form::FieldErrors;
use crate::store::Store;

#[derive(Debug, thiserror::Error)]
pub enum AuthError {
    #[error("auth: invalid credentials")]
    InvalidCredentials,
    /// Too many wrong passwords for the address: it may try again after this long.
    #[error("auth: too many tries")]
    TooManyTries(time::Duration),
    #[error("auth: first run is closed")]
    FirstRunClosed,
    #[error("auth: there is no user yet")]
    NoUser,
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
    // Serializes first-run creation: racing requests cost one hash.
    first_run: Mutex<()>,
    device: throttle::Device,
}

impl Auth {
    pub fn new(store: Store, secret_key: &str, https: bool) -> Self {
        Self {
            inner: Arc::new(Inner {
                store,
                setup_code: setup_code(secret_key),
                https,
                grants: Grants::new(secret_key),
                first_run: Mutex::new(()),
                device: throttle::Device::new(secret_key),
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

    pub fn setup_code(&self) -> &str {
        &self.inner.setup_code
    }

    pub fn grants(&self) -> &Grants {
        &self.inner.grants
    }

    /// The cookie that lets this browser past the sign-in limit for `email` from now on.
    pub fn device_cookie(&self, email: &str) -> String {
        self.inner
            .device
            .cookie(&users::normalize_email(email), self.https())
    }
}
