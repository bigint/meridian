//! Paths inside a repository, checked by their text alone before anything
//! on disk is touched.

use std::path::{Component, Path, PathBuf};

/// `relative` taken from inside `base` (itself relative, inside the
/// repository), with `.` and `..` worked out, when it stays inside the
/// repository: an absolute path, or one that climbs above the repository's
/// root, is `None`.
pub(super) fn inside(base: &Path, relative: &Path) -> Option<PathBuf> {
    let mut out = PathBuf::new();
    for component in base.components().chain(relative.components()) {
        match component {
            Component::Normal(part) => out.push(part),
            Component::CurDir => {}
            Component::ParentDir => {
                if !out.pop() {
                    return None;
                }
            }
            Component::RootDir | Component::Prefix(_) => return None,
        }
    }
    Some(out)
}
