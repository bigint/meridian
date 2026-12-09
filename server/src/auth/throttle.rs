//! Sign-in tries are limited by email address, in Postgres so every replica counts the same. A
//! browser that signed in to the address before is not held to it, so no one who knows the
//! address can keep its owner out.

use hmac::{Hmac, KeyInit as _, Mac as _};
use sha2::Sha256;
use sqlx::PgExecutor;
use subtle::ConstantTimeEq as _;
use time::{Duration, OffsetDateTime};

/// Tries for one address within [`WINDOW`] before it is refused until the window ends.
pub const MAX_FAILURES: i32 = 10;
pub const WINDOW: Duration = Duration::minutes(15);
pub const DEVICE_COOKIE: &str = "meridian_device";
/// About as long as browsers keep a cookie.
const DEVICE_MAX_AGE: Duration = Duration::days(400);

/// How long the address must wait, with `tries` counted since `first`, this one included.
fn wait(tries: i32, first: OffsetDateTime, now: OffsetDateTime) -> Option<Duration> {
    let ends = first + WINDOW;
    (tries > MAX_FAILURES && now < ends).then(|| ends - now)
}

/// Counts a try for `email` before its password is checked, so tries made at once are counted
/// too, and says how long it must wait instead if it has had too many. A right password clears
/// the count with [`succeeded`].
pub async fn attempt(
    db: &mut sqlx::PgConnection,
    email: &str,
    now: OffsetDateTime,
) -> Result<Option<Duration>, sqlx::Error> {
    sqlx::query("DELETE FROM sign_in_failures WHERE first_at < $1")
        .bind(now - WINDOW)
        .execute(&mut *db)
        .await?;
    let (tries, first) = sqlx::query_as::<_, (i32, OffsetDateTime)>(
        "INSERT INTO sign_in_failures (email_address, failures, first_at) VALUES ($1, 1, $2)
         ON CONFLICT (email_address) DO UPDATE SET
           failures = CASE WHEN sign_in_failures.first_at <= $3 THEN 1
                           ELSE sign_in_failures.failures + 1 END,
           first_at = CASE WHEN sign_in_failures.first_at <= $3 THEN $2
                           ELSE sign_in_failures.first_at END
         RETURNING failures, first_at",
    )
    .bind(email)
    .bind(now)
    .bind(now - WINDOW)
    .fetch_one(&mut *db)
    .await?;
    Ok(wait(tries, first, now))
}

/// A right password clears the count.
pub async fn succeeded(db: impl PgExecutor<'_>, email: &str) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM sign_in_failures WHERE email_address = $1")
        .bind(email)
        .execute(db)
        .await
        .map(drop)
}

/// Tells a browser that signed in to an address before by a cookie only this server can make.
#[derive(Debug)]
pub struct Device {
    key: [u8; 32],
}

impl Device {
    pub fn new(secret_key: &str) -> Self {
        Self {
            key: super::keys::derive_key(secret_key, "meridian device"),
        }
    }

    pub fn token(&self, email: &str) -> String {
        // Any key length is a valid HMAC key.
        let mut mac = Hmac::<Sha256>::new_from_slice(&self.key).unwrap_or_else(|_| unreachable!());
        mac.update(email.as_bytes());
        hex::encode(mac.finalize().into_bytes())
    }

    pub fn knows(&self, cookie: &str, email: &str) -> bool {
        !cookie.is_empty() && bool::from(cookie.as_bytes().ct_eq(self.token(email).as_bytes()))
    }

    pub fn cookie(&self, email: &str, https: bool) -> String {
        let secure = if https { "; Secure" } else { "" };
        format!(
            "{DEVICE_COOKIE}={}; Path=/api/session; Max-Age={}; HttpOnly{secure}; SameSite=Strict",
            self.token(email),
            DEVICE_MAX_AGE.whole_seconds()
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn at(minutes: i64) -> OffsetDateTime {
        OffsetDateTime::UNIX_EPOCH + Duration::minutes(minutes)
    }

    #[test]
    fn a_few_wrong_passwords_never_lock_anyone_out() {
        // Each try is counted as it starts: the tenth is still let through.
        assert_eq!(wait(MAX_FAILURES, at(0), at(1)), None);
    }

    #[test]
    fn too_many_wrong_passwords_lock_the_address_for_the_rest_of_the_window() {
        assert_eq!(
            wait(MAX_FAILURES + 1, at(0), at(5)),
            Some(WINDOW - Duration::minutes(5))
        );
    }

    #[test]
    fn the_lock_ends_with_the_window() {
        assert_eq!(wait(MAX_FAILURES + 1, at(0), at(0) + WINDOW), None);
    }

    #[test]
    fn a_browser_that_signed_in_before_is_known_for_that_address_only() {
        let device = Device::new("secret");
        let cookie = device.token("owner@example.com");
        assert!(device.knows(&cookie, "owner@example.com"));
        assert!(!device.knows(&cookie, "other@example.com"));
        assert!(!device.knows("", "owner@example.com"));
        assert!(!Device::new("another secret").knows(&cookie, "owner@example.com"));
    }
}
