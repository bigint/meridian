//! One-line error messages that carry each error's causes, for places that
//! need a string: error bodies, log fields, and the CLI's output.

use std::error::Error;

/// `err` and each of its sources, joined by `: `.
pub fn report(err: &(dyn Error + 'static)) -> String {
    let mut out = err.to_string();
    let mut source = err.source();
    while let Some(cause) = source {
        out.push_str(": ");
        out.push_str(&cause.to_string());
        source = cause.source();
    }
    out
}
