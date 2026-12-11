use std::io;
use std::path::Path;

#[derive(Debug, Clone, Copy)]
pub struct Usage {
    pub total: u64,
    pub used: u64,
}

#[cfg(target_os = "linux")]
pub fn usage(path: &Path) -> io::Result<Usage> {
    let stat = nix::sys::statfs::statfs(path).map_err(io::Error::from)?;
    // The field types differ between architectures and C libraries.
    let (Some(block), Some(blocks), Some(free)) = (
        as_u64(stat.block_size()),
        as_u64(stat.blocks()),
        as_u64(stat.blocks_free()),
    ) else {
        return Err(io::Error::other("statfs reported a negative size"));
    };
    Ok(Usage {
        total: blocks * block,
        used: (blocks - free) * block,
    })
}

#[cfg(target_os = "linux")]
fn as_u64<T: TryInto<u64>>(value: T) -> Option<u64> {
    value.try_into().ok()
}

#[cfg(not(target_os = "linux"))]
pub fn usage(_path: &Path) -> io::Result<Usage> {
    Err(io::ErrorKind::Unsupported.into())
}
