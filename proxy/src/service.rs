//! The record of one routed application, shared by the routing table, the
//! state file and the control API, and what a name may be.

pub use meridian_proto::proxy::Service;

/// Whether `name` is a service name: `^[a-z0-9][a-z0-9_-]*$`. A destination
/// may hold underscores, so a name may too.
pub fn valid_name(name: &str) -> bool {
    let mut bytes = name.bytes();
    bytes
        .next()
        .is_some_and(|b| b.is_ascii_lowercase() || b.is_ascii_digit())
        && bytes.all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'_' || b == b'-')
}
