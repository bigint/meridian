use std::io;
use std::path::Path;

#[cfg(target_os = "linux")]
pub fn used(path: &Path) -> io::Result<u64> {
    let stat = nix::sys::statfs::statfs(path).map_err(io::Error::from)?;
    // The field types differ between architectures and C libraries.
    let (Some(block), Some(blocks), Some(free)) = (
        as_u64(stat.block_size()),
        as_u64(stat.blocks()),
        as_u64(stat.blocks_free()),
    ) else {
        return Err(io::Error::other("statfs reported a negative size"));
    };
    Ok((blocks - free) * block)
}

#[cfg(target_os = "linux")]
fn as_u64<T: TryInto<u64>>(value: T) -> Option<u64> {
    value.try_into().ok()
}

#[cfg(not(target_os = "linux"))]
pub fn used(_path: &Path) -> io::Result<u64> {
    Err(io::ErrorKind::Unsupported.into())
}
