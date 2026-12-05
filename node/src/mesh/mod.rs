//! Keeps this server on Meridian's WireGuard mesh: interface [`INTERFACE`]
//! with the server's mesh address, a peer for every other server, a route
//! to each peer's container subnet, and the firewall rules that let
//! containers on different servers reach each other but not the servers
//! themselves. The kernel's WireGuard comes first, an in-process userspace
//! device when the kernel has none.
//! `meridian-node` calls [`Mesh::apply`] when the mesh changes, and again
//! every minute to repair what the host lost; `meridian-node mesh-key`
//! prints [`public_key`] for the installer's join request.
//!
//! The mesh is Linux's: elsewhere [`Mesh::apply`] says so, and only the key
//! works.

mod key;
#[cfg(target_os = "linux")]
mod linux;

use std::fmt;
use std::path::{Path, PathBuf};

use meridian_proto::node;
use tokio_util::sync::CancellationToken;

pub use self::key::KeyError;
#[cfg(target_os = "linux")]
use self::linux::ApplyError;
use crate::env_or;

/// The mesh's network interface.
#[cfg(target_os = "linux")]
pub const INTERFACE: &str = "wg0";
/// The mesh runs over the tailnet, whose own MTU is 1280: this leaves room
/// for WireGuard's overhead (80 bytes over IPv6) inside it, so no packet
/// of the mesh's is split in two on its way.
#[cfg(target_os = "linux")]
pub const MTU: u32 = 1200;
/// Holds every node's container subnet.
#[cfg(target_os = "linux")]
pub const CONTAINER_RANGE: &str = "10.211.0.0/16";
/// Holds every server's mesh address.
#[cfg(target_os = "linux")]
pub const SERVER_RANGE: &str = "10.210.0.0/16";
/// The bridge of BuildKit's Docker network on a builder, where every
/// build's own code runs: kept off the other two ranges, every other
/// private address and the builder itself. Matched by interface, not
/// address, since a privileged build can forge its source.
#[cfg(target_os = "linux")]
pub const BUILD_BRIDGE: &str = "meridian-build";
/// Where the private key lives unless `MERIDIAN_MESH_KEY` says otherwise.
pub const DEFAULT_KEY_PATH: &str = "/var/lib/meridian-node/wg.key";

/// `MERIDIAN_MESH_KEY`, else [`DEFAULT_KEY_PATH`].
pub fn key_path_from_env() -> PathBuf {
    env_or("MERIDIAN_MESH_KEY", DEFAULT_KEY_PATH).into()
}

/// The mesh could not be read or applied.
#[derive(Debug, thiserror::Error)]
pub enum MeshError {
    #[cfg(not(target_os = "linux"))]
    #[error("Meridian's mesh needs Linux")]
    NeedsLinux,
    #[error(transparent)]
    Key(#[from] KeyError),
    /// The key file's work ran on a blocking thread that didn't finish.
    #[cfg(target_os = "linux")]
    #[error("reading the mesh key")]
    KeyTask(#[source] tokio::task::JoinError),
    #[cfg(target_os = "linux")]
    #[error(transparent)]
    Apply(#[from] ApplyError),
}

/// Reads this server's WireGuard private key from `path`, or makes one
/// there with mode 0600 (and its directory with 0700) if there is none,
/// and returns its public key in WireGuard's base64. Two racing calls end
/// with the same key. Works on any OS.
pub fn public_key(path: &Path) -> Result<String, MeshError> {
    Ok(key::PrivateKey::load_or_create(path)?.public_base64())
}

/// This server's side of the mesh, kept across passes: whatever the
/// userspace device needs runs until the shutdown token is cancelled.
pub struct Mesh {
    key_path: PathBuf,
    shutdown: CancellationToken,
    /// The in-process WireGuard device, once the kernel turned out to have
    /// none. Dropping it takes `wg0` down, so it lives as long as this.
    #[cfg(target_os = "linux")]
    userspace: Option<linux::Userspace>,
}

impl fmt::Debug for Mesh {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        let mut out = f.debug_struct("Mesh");
        out.field("key_path", &self.key_path);
        #[cfg(target_os = "linux")]
        out.field("userspace", &self.userspace.is_some());
        out.finish_non_exhaustive()
    }
}

impl Mesh {
    /// A mesh keyed by the private key at `key_path`, made on first use.
    pub fn new(key_path: PathBuf, shutdown: CancellationToken) -> Self {
        Self {
            key_path,
            shutdown,
            #[cfg(target_os = "linux")]
            userspace: None,
        }
    }

    /// Makes [`INTERFACE`] match `mesh`: its key, address, MTU and peers,
    /// the routes to the peers' container subnets, and the firewall rules,
    /// which let this node's containers ask its private DNS when it serves
    /// one on the units' network, whose bridge on the host is `dns_bridge`.
    /// Applying the same mesh again only restores what the host lost: peers
    /// that stay keep their sessions, and only departed ones are removed.
    #[cfg(target_os = "linux")]
    pub async fn apply(
        &mut self,
        mesh: &node::Mesh,
        dns_bridge: Option<&str>,
    ) -> Result<(), MeshError> {
        let path = self.key_path.clone();
        let key = tokio::task::spawn_blocking(move || key::PrivateKey::load_or_create(&path))
            .await
            .map_err(MeshError::KeyTask)??;
        linux::apply(&key, mesh, dns_bridge, &mut self.userspace, &self.shutdown).await?;
        Ok(())
    }

    /// The mesh is WireGuard on a Linux server; there is nothing to apply
    /// here.
    #[cfg(not(target_os = "linux"))]
    #[expect(
        clippy::unused_async,
        clippy::unused_async_trait_impl,
        reason = "the same signature as Linux's, which awaits netlink and iptables"
    )]
    pub async fn apply(
        &mut self,
        mesh: &node::Mesh,
        dns_bridge: Option<&str>,
    ) -> Result<(), MeshError> {
        let _ = (mesh, dns_bridge, &self.key_path, &self.shutdown);
        Err(MeshError::NeedsLinux)
    }
}
