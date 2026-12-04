//! This server's WireGuard private key: made once, kept in a file only root
//! reads, and never logged. Meridian learns only its public half, which
//! `meridian-node mesh-key` prints for the installer's join request.

use std::fmt;
use std::fs::{self, DirBuilder};
use std::io::{self, Write as _};
use std::os::unix::fs::DirBuilderExt as _;
use std::path::{Path, PathBuf};

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use x25519_dalek::{PublicKey, StaticSecret};

/// The key file could not be read or made.
#[derive(Debug, thiserror::Error)]
pub enum KeyError {
    #[error("mesh key {}", path.display())]
    Read {
        path: PathBuf,
        #[source]
        source: io::Error,
    },
    #[error("mesh key {}: not a WireGuard private key", path.display())]
    Invalid { path: PathBuf },
    #[error("mesh key {}: making it", path.display())]
    Create {
        path: PathBuf,
        #[source]
        source: io::Error,
    },
}

/// A WireGuard private key.
pub(crate) struct PrivateKey(StaticSecret);

impl fmt::Debug for PrivateKey {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("PrivateKey(<redacted>)")
    }
}

impl PrivateKey {
    /// The key at `path`, or a new one written there if there is none. The
    /// new key is written beside `path` and moved into place only if `path`
    /// is still free, so a reader never sees half a key, and two racing
    /// calls both end with whichever key landed first.
    pub(crate) fn load_or_create(path: &Path) -> Result<Self, KeyError> {
        match fs::read_to_string(path) {
            Ok(text) => Self::parse(path, &text),
            Err(err) if err.kind() == io::ErrorKind::NotFound => Self::create(path),
            Err(source) => Err(KeyError::Read {
                path: path.to_owned(),
                source,
            }),
        }
    }

    fn parse(path: &Path, text: &str) -> Result<Self, KeyError> {
        let invalid = || KeyError::Invalid {
            path: path.to_owned(),
        };
        let bytes = STANDARD.decode(text.trim()).map_err(|_| invalid())?;
        let bytes: [u8; 32] = bytes.try_into().map_err(|_| invalid())?;
        Ok(Self(StaticSecret::from(bytes)))
    }

    fn create(path: &Path) -> Result<Self, KeyError> {
        let failed = |source| KeyError::Create {
            path: path.to_owned(),
            source,
        };
        let key = Self::generate();
        let dir = match path.parent() {
            Some(dir) if !dir.as_os_str().is_empty() => dir,
            _ => Path::new("."),
        };
        DirBuilder::new()
            .recursive(true)
            .mode(0o700)
            .create(dir)
            .map_err(failed)?;
        // tempfile makes the file 0600 before anything is written to it.
        let mut file = tempfile::Builder::new()
            .prefix(".wg.key-")
            .tempfile_in(dir)
            .map_err(failed)?;
        writeln!(file, "{}", STANDARD.encode(key.0.as_bytes())).map_err(failed)?;
        file.as_file().sync_all().map_err(failed)?;
        match file.persist_noclobber(path) {
            Ok(_) => Ok(key),
            Err(err) if err.error.kind() == io::ErrorKind::AlreadyExists => {
                // Another call made the key first: everyone uses that one.
                Self::load_or_create(path)
            }
            Err(err) => Err(failed(err.error)),
        }
    }

    /// A new key, clamped as `wg genkey` makes them.
    fn generate() -> Self {
        let mut bytes = StaticSecret::random().to_bytes();
        bytes[0] &= 0b1111_1000;
        bytes[31] &= 0b0111_1111;
        bytes[31] |= 0b0100_0000;
        Self(StaticSecret::from(bytes))
    }

    /// The raw private key, for the WireGuard device.
    #[cfg(target_os = "linux")]
    pub(crate) fn to_bytes(&self) -> [u8; 32] {
        self.0.to_bytes()
    }

    /// The public key, in WireGuard's base64.
    pub(crate) fn public_base64(&self) -> String {
        STANDARD.encode(PublicKey::from(&self.0).as_bytes())
    }
}
