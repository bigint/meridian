//! Known devices, the OWASP "device cookie": a successful sign-in leaves a
//! long-lived `meridian_device` cookie in the browser saying it has signed
//! in as this user before. A sign-in that carries one for the email address
//! it tries is spared the limit on attempts from everyone together, so
//! strangers spending that budget can't lock the user out of a browser they
//! have used before. It is limited per device instead, so a stolen cookie is
//! no way to guess quickly.
//!
//! The cookie is `base64url(JSON {"u": user, "n": nonce, "e": expires})`, a
//! dot, and `base64url(HMAC-SHA256(key, first part "." hex SHA-256 of the
//! user's password hash))`, the key derived from `MERIDIAN_SECRET_KEY`. The
//! password hash is in the signature, so a new password, from settings or
//! `meridian reset-password`, retires every cookie made before it.

use base64::Engine as _;
use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use hmac::{Hmac, KeyInit as _, Mac as _};
use serde::{Deserialize, Serialize};
use sha2::{Digest as _, Sha256};
use subtle::ConstantTimeEq as _;
use time::{Duration, OffsetDateTime};
use uuid::Uuid;

use super::keys::derive_key;
use super::users::normalize_email;
use super::{Auth, AuthError};
use crate::store;

/// The cookie's name.
pub const DEVICE_COOKIE: &str = "meridian_device";
/// How long a device stays known after it last signed in.
pub const DEVICE_LASTS: Duration = Duration::days(365);
/// The only path the cookie is sent to: signing in, which alone reads it.
const DEVICE_COOKIE_PATH: &str = "/api/session";

type HmacSha256 = Hmac<Sha256>;

#[derive(Serialize, Deserialize)]
struct Body {
    #[serde(rename = "u")]
    user: Uuid,
    #[serde(rename = "n")]
    nonce: String,
    #[serde(rename = "e")]
    expires: i64,
}

/// A browser that has signed in as the user it tries now, with their
/// current password. It names the device's own sign-in limit.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct KnownDevice(String);

impl KnownDevice {
    /// The device's key in the per-device limit.
    pub(super) fn limit_key(&self) -> &str {
        &self.0
    }
}

/// Signs and checks device cookies. Cloning it is cheap.
#[derive(Clone)]
pub struct Devices {
    key: [u8; 32],
}

impl std::fmt::Debug for Devices {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("Devices")
    }
}

impl Devices {
    /// Device cookies keyed from the install's secret.
    pub fn new(secret: &str) -> Self {
        Self {
            key: derive_key::<32>(secret, "meridian device cookies"),
        }
    }

    /// A new cookie value for `user`, whose password hash is
    /// `password_hash`, good until [`DEVICE_LASTS`] from `now`.
    fn make(&self, user: Uuid, password_hash: &str, now: OffsetDateTime) -> String {
        let mut nonce = [0u8; 16];
        rand::fill(&mut nonce);
        let body = Body {
            user,
            nonce: URL_SAFE_NO_PAD.encode(nonce),
            expires: (now + DEVICE_LASTS).unix_timestamp(),
        };
        // A struct of an integer, a string and an integer always serializes.
        let json = serde_json::to_vec(&body).unwrap_or_default();
        let payload = URL_SAFE_NO_PAD.encode(json);
        let signature = self.sign(&payload, password_hash);
        format!("{payload}.{signature}")
    }

    /// The cookie's body before its signature is checked, if it is shaped
    /// like one and not yet expired at `now`. It is a filter that saves a
    /// database read, never a reason to trust the cookie.
    fn unchecked(value: &str, now: OffsetDateTime) -> Option<(&str, &str, Body)> {
        let (payload, signature) = value.split_once('.')?;
        let raw = URL_SAFE_NO_PAD.decode(payload).ok()?;
        let body: Body = serde_json::from_slice(&raw).ok()?;
        (now.unix_timestamp() < body.expires).then_some((payload, signature, body))
    }

    /// Whether `signature` signs `payload` for a user whose password hash is
    /// `password_hash`.
    fn genuine(&self, payload: &str, signature: &str, password_hash: &str) -> bool {
        // Compare the text, not decoded bytes: a decoder forgives other
        // spellings of the same bytes.
        let want = self.sign(payload, password_hash);
        bool::from(signature.as_bytes().ct_eq(want.as_bytes()))
    }

    fn sign(&self, payload: &str, password_hash: &str) -> String {
        let hash_digest = hex::encode(Sha256::digest(password_hash.as_bytes()));
        // HMAC takes a key of any length, so new_from_slice can't fail; the
        // empty signature it would fall back to matches no cookie.
        let Ok(mut mac) = HmacSha256::new_from_slice(&self.key) else {
            return String::new();
        };
        mac.update(payload.as_bytes());
        mac.update(b".");
        mac.update(hash_digest.as_bytes());
        URL_SAFE_NO_PAD.encode(mac.finalize().into_bytes())
    }
}

impl Auth {
    /// The device a sign-in's `meridian_device` cookie names, when the
    /// cookie is genuine, current, and made for the user with this email
    /// address while their password was the one it is now. Anything else is
    /// `None`, and the sign-in is limited as a stranger's.
    pub async fn known_device(
        &self,
        cookie: &str,
        email: &str,
    ) -> Result<Option<KnownDevice>, AuthError> {
        let Some((payload, signature, body)) = Devices::unchecked(cookie, store::now()) else {
            return Ok(None);
        };
        let email = normalize_email(email);
        if email.is_empty() {
            return Ok(None);
        }
        let row = sqlx::query_as::<_, (Uuid, String)>(
            "SELECT id, password_hash FROM users WHERE email_address = $1",
        )
        .bind(email)
        .fetch_optional(self.store().read())
        .await
        .map_err(AuthError::store("find user"))?;
        let Some((id, password_hash)) = row else {
            return Ok(None);
        };
        let known = id == body.user && self.devices().genuine(payload, signature, &password_hash);
        Ok(known.then_some(KnownDevice(body.nonce)))
    }

    /// The `Set-Cookie` value that makes this browser a known device of
    /// `user_id`'s, signed over their password as it is now.
    pub async fn device_cookie(&self, user_id: Uuid) -> Result<String, AuthError> {
        let password_hash =
            sqlx::query_scalar::<_, String>("SELECT password_hash FROM users WHERE id = $1")
                .bind(user_id)
                .fetch_one(self.store().read())
                .await
                .map_err(AuthError::store("find user"))?;
        let value = self.devices().make(user_id, &password_hash, store::now());
        let secure = if self.https() { "; Secure" } else { "" };
        Ok(format!(
            "{DEVICE_COOKIE}={value}; Path={DEVICE_COOKIE_PATH}; Max-Age={}; HttpOnly{secure}; SameSite=Lax",
            DEVICE_LASTS.whole_seconds()
        ))
    }
}
