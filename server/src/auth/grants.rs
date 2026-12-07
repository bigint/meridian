//! A grant names its reader and exact subjects, so it can't be passed on or widened, and it lapses.

use base64::Engine as _;
use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use hmac::{Hmac, KeyInit as _, Mac as _};
use serde::{Deserialize, Serialize};
use sha2::Sha256;
use subtle::ConstantTimeEq as _;
use time::{Duration, OffsetDateTime};
use uuid::Uuid;

pub const GRANT_LASTS: Duration = Duration::hours(12);

type HmacSha256 = Hmac<Sha256>;

#[derive(Serialize, Deserialize)]
struct Body {
    #[serde(rename = "u")]
    user: Uuid,
    #[serde(rename = "s", default)]
    subject: Vec<String>,
    #[serde(rename = "e")]
    expires: i64,
}

#[derive(Clone)]
pub struct Grants {
    key: [u8; 32],
}

impl std::fmt::Debug for Grants {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("Grants")
    }
}

impl Grants {
    pub fn new(secret: &str) -> Self {
        Self {
            key: mac(secret.as_bytes(), b"meridian live grants"),
        }
    }

    pub fn grant(&self, user: Uuid, subject: &[&str], now: OffsetDateTime) -> String {
        let body = Body {
            user,
            subject: subject.iter().map(|s| (*s).to_owned()).collect(),
            expires: (now + GRANT_LASTS).unix_timestamp(),
        };
        // A struct of an integer, strings and an integer always serializes.
        let json = serde_json::to_vec(&body).unwrap_or_default();
        let payload = URL_SAFE_NO_PAD.encode(json);
        let signature = self.sign(&payload);
        format!("{payload}.{signature}")
    }

    pub fn verify(&self, grant: &str, user: Uuid, now: OffsetDateTime) -> Option<Vec<String>> {
        let (payload, signature) = grant.split_once('.')?;
        // Compare the text: a decoder forgives other spellings of the same bytes.
        let want = self.sign(payload);
        if !bool::from(signature.as_bytes().ct_eq(want.as_bytes())) {
            return None;
        }
        let raw = URL_SAFE_NO_PAD.decode(payload).ok()?;
        let body: Body = serde_json::from_slice(&raw).ok()?;
        (body.user == user && now.unix_timestamp() < body.expires).then_some(body.subject)
    }

    fn sign(&self, payload: &str) -> String {
        URL_SAFE_NO_PAD.encode(mac(&self.key, payload.as_bytes()))
    }
}

fn mac(key: &[u8], message: &[u8]) -> [u8; 32] {
    // HMAC takes a key of any length, so this can't fail.
    let Ok(mut m) = HmacSha256::new_from_slice(key) else {
        return [0u8; 32];
    };
    m.update(message);
    m.finalize().into_bytes().into()
}
