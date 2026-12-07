use std::io;
use std::path::Path;

#[derive(Debug, Clone, Copy)]
pub struct Usage {
    pub total: u64,
    pub used: u64,
}

/// A tmpfs (as in Docker-in-Docker) describes memory, not disk, so it is refused.
#[cfg(target_os = "linux")]
pub fn usage(path: &Path) -> io::Result<Usage> {
    use nix::sys::statfs::{TMPFS_MAGIC, statfs};

    /// Missing from nix.
    const RAMFS_MAGIC: u64 = 0x8584_58f6;

    let stat = statfs(path).map_err(io::Error::from)?;
    let kind = stat.filesystem_type();
    if kind == TMPFS_MAGIC || as_u64(kind.0) == Some(RAMFS_MAGIC) {
        return Err(io::Error::other(
            "the filesystem lives in memory, not on a disk",
        ));
    }
    // The field types differ between architectures and C libraries.
    let (Some(block), Some(blocks), Some(free)) = (
        as_u64(stat.block_size()),
        as_u64(stat.blocks()),
        as_u64(stat.blocks_free()),
    ) else {
        return Err(io::Error::other("statfs reported a negative size"));
    };
    let used_blocks = blocks
        .checked_sub(free)
        .ok_or_else(|| io::Error::other("statfs reported more free blocks than blocks"))?;
    match (blocks.checked_mul(block), used_blocks.checked_mul(block)) {
        (Some(total), Some(used)) => Ok(Usage { total, used }),
        _ => Err(io::Error::other("statfs reported an impossible size")),
    }
}

#[cfg(target_os = "linux")]
fn as_u64<T: TryInto<u64>>(value: T) -> Option<u64> {
    value.try_into().ok()
}

#[cfg(not(target_os = "linux"))]
pub fn usage(_path: &Path) -> io::Result<Usage> {
    Err(io::ErrorKind::Unsupported.into())
}
