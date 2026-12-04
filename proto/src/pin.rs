//! TLS to Meridian for meridian-node and the agent: the system roots, or only the one
//! certificate key `MERIDIAN_PIN` names, so a server can reach a Meridian on
//! a bare IP or a self-signed certificate without trusting anyone else.
//!
//! A pin is `sha256//` and the standard base64 of the SHA-256 of the leaf
//! certificate's DER `SubjectPublicKeyInfo`, as `install.sh` prints it:
//!
//! ```text
//! openssl x509 -in cert.pem -pubkey -noout | openssl pkey -pubin -outform der \
//!   | openssl dgst -sha256 -binary | openssl base64 -A
//! ```
//!
//! With a pin, the name and issuer don't matter; the handshake's signatures
//! are still checked, so the peer must hold the key.

use std::fmt;
use std::str::FromStr;
use std::sync::Arc;

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use ring::digest::{SHA256, SHA256_OUTPUT_LEN, digest};
use rustls::client::danger::{HandshakeSignatureValid, ServerCertVerified, ServerCertVerifier};
use rustls::crypto::{CryptoProvider, WebPkiSupportedAlgorithms};
use rustls::server::ParsedCertificate;
use rustls::{
    CertificateError, ClientConfig, DigitallySignedStruct, OtherError, RootCertStore,
    SignatureScheme,
};
use rustls_pki_types::{CertificateDer, ServerName, UnixTime};

/// What every pin starts with.
pub const PIN_PREFIX: &str = "sha256//";

/// The environment variable meridian-node and the agent read a pin from.
pub const PIN_ENV: &str = "MERIDIAN_PIN";

/// The SHA-256 of a certificate's `SubjectPublicKeyInfo`.
#[derive(Clone, Copy, PartialEq, Eq, Hash)]
pub struct Pin([u8; SHA256_OUTPUT_LEN]);

impl Pin {
    /// The pin of a DER `SubjectPublicKeyInfo`, the whole SEQUENCE.
    pub fn of_spki(spki: &[u8]) -> Self {
        let mut sum = [0; SHA256_OUTPUT_LEN];
        sum.copy_from_slice(digest(&SHA256, spki).as_ref());
        Self(sum)
    }

    /// The pin of `cert`'s key; an error when `cert` isn't a certificate.
    pub fn of(cert: &CertificateDer<'_>) -> Result<Self, rustls::Error> {
        let parsed = ParsedCertificate::try_from(cert)?;
        Ok(Self::of_spki(parsed.subject_public_key_info().as_ref()))
    }

    pub fn as_bytes(&self) -> &[u8; SHA256_OUTPUT_LEN] {
        &self.0
    }

    /// `MERIDIAN_PIN`'s value, trimmed: none when it is empty.
    pub fn from_setting(value: &str) -> Result<Option<Self>, InvalidPin> {
        let value = value.trim();
        if value.is_empty() {
            return Ok(None);
        }
        value.parse().map(Some)
    }
}

impl FromStr for Pin {
    type Err = InvalidPin;

    fn from_str(s: &str) -> Result<Self, Self::Err> {
        s.strip_prefix(PIN_PREFIX)
            .and_then(|b64| STANDARD.decode(b64).ok())
            .and_then(|raw| <[u8; SHA256_OUTPUT_LEN]>::try_from(raw).ok())
            .map(Self)
            .ok_or_else(|| InvalidPin(s.to_owned()))
    }
}

impl fmt::Display for Pin {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{PIN_PREFIX}{}", STANDARD.encode(self.0))
    }
}

impl fmt::Debug for Pin {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        fmt::Display::fmt(self, f)
    }
}

/// A `MERIDIAN_PIN` that isn't a pin.
#[derive(Debug, thiserror::Error)]
#[error("MERIDIAN_PIN must be sha256// and the base64 of a SHA-256, got {0:?}")]
pub struct InvalidPin(pub String);

/// Meridian's certificate has another key than the pin.
#[derive(thiserror::Error)]
#[error("meridian's certificate is {got}, which doesn't match the pin {want}")]
pub struct PinMismatch {
    pub got: Pin,
    pub want: Pin,
}

/// The message itself: rustls shows a certificate error by its `Debug`.
impl fmt::Debug for PinMismatch {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        fmt::Display::fmt(self, f)
    }
}

/// Trusts the one key a pin names, whatever the certificate's name, issuer
/// or dates.
#[derive(Debug)]
pub struct PinnedVerifier {
    pin: Pin,
    algorithms: WebPkiSupportedAlgorithms,
}

impl PinnedVerifier {
    /// A verifier for `pin` that checks handshake signatures with
    /// `provider`'s algorithms.
    pub fn new(pin: Pin, provider: &CryptoProvider) -> Self {
        Self {
            pin,
            algorithms: provider.signature_verification_algorithms,
        }
    }

    pub fn pin(&self) -> Pin {
        self.pin
    }
}

impl ServerCertVerifier for PinnedVerifier {
    fn verify_server_cert(
        &self,
        end_entity: &CertificateDer<'_>,
        _intermediates: &[CertificateDer<'_>],
        _server_name: &ServerName<'_>,
        _ocsp_response: &[u8],
        _now: UnixTime,
    ) -> Result<ServerCertVerified, rustls::Error> {
        let got = Pin::of(end_entity)?;
        if got != self.pin {
            let mismatch = PinMismatch {
                got,
                want: self.pin,
            };
            return Err(rustls::Error::InvalidCertificate(CertificateError::Other(
                OtherError(Arc::new(mismatch)),
            )));
        }
        Ok(ServerCertVerified::assertion())
    }

    fn verify_tls12_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, rustls::Error> {
        rustls::crypto::verify_tls12_signature(message, cert, dss, &self.algorithms)
    }

    fn verify_tls13_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, rustls::Error> {
        rustls::crypto::verify_tls13_signature(message, cert, dss, &self.algorithms)
    }

    fn supported_verify_schemes(&self) -> Vec<SignatureScheme> {
        self.algorithms.supported_schemes()
    }
}

/// TLS could not be set up.
#[derive(Debug, thiserror::Error)]
pub enum TlsError {
    #[error("setting up TLS")]
    Rustls(#[source] rustls::Error),
}

/// The TLS provider for everything Meridian runs: aws-lc-rs, offering the
/// X25519MLKEM768 post-quantum hybrid first, so a peer that has it never
/// agrees keys over a 256-bit curve alone.
pub fn provider() -> CryptoProvider {
    rustls::crypto::aws_lc_rs::default_provider()
}

/// [`provider`] narrowed to X25519MLKEM768: for connections between
/// Meridian's own pieces, which all have it, so none falls back to a
/// classical key exchange.
pub fn post_quantum_provider() -> CryptoProvider {
    CryptoProvider {
        kx_groups: vec![rustls::crypto::aws_lc_rs::kx_group::X25519MLKEM768],
        ..provider()
    }
}

/// Makes [`provider`] the process's TLS provider, for anything that builds
/// its own rustls config, such as a reqwest client without
/// `use_preconfigured_tls`. Call it first thing in `main`; a second call
/// changes nothing.
pub fn install_provider() {
    // An error only means a provider is installed already.
    let _ = provider().install_default();
}

/// The client TLS config for Meridian: with a pin, only that key; without
/// one, the system's roots. TLS 1.3 only, as the post-quantum key exchange
/// needs, with no ALPN, so it works as is for reqwest's
/// `use_preconfigured_tls` and for tokio-tungstenite's `Connector::Rustls`.
pub fn client_config(pin: Option<Pin>) -> Result<ClientConfig, TlsError> {
    let provider = Arc::new(post_quantum_provider());
    let builder = ClientConfig::builder_with_provider(Arc::clone(&provider))
        .with_protocol_versions(&[&rustls::version::TLS13])
        .map_err(TlsError::Rustls)?;
    let config = match pin {
        Some(pin) => builder
            .dangerous()
            .with_custom_certificate_verifier(Arc::new(PinnedVerifier::new(pin, &provider)))
            .with_no_client_auth(),
        None => builder
            .with_root_certificates(system_roots())
            .with_no_client_auth(),
    };
    Ok(config)
}

/// The system's trusted roots. Unreadable or unparsable ones are skipped,
/// as Go skips them; with none at all, every handshake fails as untrusted,
/// which names the problem better than failing here.
fn system_roots() -> RootCertStore {
    let mut roots = RootCertStore::empty();
    roots.add_parsable_certificates(rustls_native_certs::load_native_certs().certs);
    roots
}
