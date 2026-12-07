use std::sync::Arc;

use rustls::crypto::CryptoProvider;
use rustls::{ClientConfig, RootCertStore};

#[derive(Debug, thiserror::Error)]
pub enum TlsError {
    #[error("setting up TLS")]
    Rustls(#[source] rustls::Error),
}

pub fn provider() -> CryptoProvider {
    rustls::crypto::aws_lc_rs::default_provider()
}

/// Call first thing in `main`; a second call changes nothing.
pub fn install_provider() {
    // An error only means a provider is installed already.
    let _ = provider().install_default();
}

/// No ALPN, so it works as is for reqwest and tokio-tungstenite.
pub fn client_config() -> Result<ClientConfig, TlsError> {
    let config = ClientConfig::builder_with_provider(Arc::new(provider()))
        .with_safe_default_protocol_versions()
        .map_err(TlsError::Rustls)?
        .with_root_certificates(system_roots())
        .with_no_client_auth();
    Ok(config)
}

/// Bad roots are skipped; with none, handshakes fail as untrusted, which names the problem better.
fn system_roots() -> RootCertStore {
    let mut roots = RootCertStore::empty();
    roots.add_parsable_certificates(rustls_native_certs::load_native_certs().certs);
    roots
}
