//! Past the soft `RLIMIT_NOFILE` every accept and connect fails, so raise it.

use std::io;

use nix::errno::Errno;
use nix::sys::resource::{Resource, getrlimit, setrlimit};

use meridian_proto::runtime::report;

/// Linux's default `nr_open`; an unlimited hard limit can't be a soft one.
const MAX_NOFILE: u64 = 1 << 20;

/// Never fails: a limit that can't be raised is used as it is.
pub fn raise_nofile() {
    let (soft, hard) = match getrlimit(Resource::RLIMIT_NOFILE) {
        Ok(limits) => limits,
        Err(err) => {
            tracing::warn!(error = %report(&err), "read the file descriptor limit");
            return;
        }
    };
    let wanted = hard.min(MAX_NOFILE);
    if soft >= wanted {
        tracing::info!(nofile = soft, "file descriptor limit");
        return;
    }
    match setrlimit(Resource::RLIMIT_NOFILE, wanted, hard) {
        Ok(()) => tracing::info!(
            nofile = wanted,
            was = soft,
            "raised the file descriptor limit"
        ),
        Err(err) => tracing::warn!(
            error = %report(&err),
            nofile = soft,
            hard,
            "could not raise the file descriptor limit",
        ),
    }
}

pub fn out_of_fds(err: &io::Error) -> bool {
    matches!(
        err.raw_os_error().map(Errno::from_raw),
        Some(Errno::EMFILE | Errno::ENFILE | Errno::ENOBUFS | Errno::ENOMEM)
    )
}
