//! TLS for everything Meridian runs: rustls on aws-lc-rs, with the
//! X25519MLKEM768 post-quantum hybrid first. Meridian itself speaks plain
//! HTTP; HTTPS to it is whatever sits in front, such as Tailscale Serve or a
//! Cloudflare Tunnel, so meridian-node, its agent and meridian-builder check
//! an `https://` Meridian against the system's trusted roots, like any HTTPS
//! client.

use std::sync::Arc;

use rustls::crypto::CryptoProvider;
use rustls::{ClientConfig, RootCertStore};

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

/// Makes [`provider`] the process's TLS provider, for anything that builds
/// its own rustls config, such as a reqwest client without
/// `use_preconfigured_tls`. Call it first thing in `main`; a second call
/// changes nothing.
pub fn install_provider() {
    // An error only means a provider is installed already.
    let _ = provider().install_default();
}

/// The client TLS config for an `https://` Meridian: the system's roots,
/// TLS 1.3 and 1.2, with no ALPN, so it works as is for reqwest's
/// `use_preconfigured_tls` and for tokio-tungstenite's `Connector::Rustls`.
/// Whatever is in front of Meridian chooses the key exchange: the
/// post-quantum hybrid is offered first, never required.
pub fn client_config() -> Result<ClientConfig, TlsError> {
    let config = ClientConfig::builder_with_provider(Arc::new(provider()))
        .with_safe_default_protocol_versions()
        .map_err(TlsError::Rustls)?
        .with_root_certificates(system_roots())
        .with_no_client_auth();
    Ok(config)
}

/// The system's trusted roots. Unreadable or unparsable ones are skipped;
/// with none at all, every handshake fails as untrusted,
/// which names the problem better than failing here.
fn system_roots() -> RootCertStore {
    let mut roots = RootCertStore::empty();
    roots.add_parsable_certificates(rustls_native_certs::load_native_certs().certs);
    roots
}
