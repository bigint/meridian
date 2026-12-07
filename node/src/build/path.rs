use std::path::{Component, Path, PathBuf};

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
