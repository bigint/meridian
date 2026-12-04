//! One-line error messages that carry each error's causes, for places that
//! need a string: error bodies, log fields, the health a snapshot reports,
//! and the CLI's output.

use std::error::Error;

/// `err` and each of its sources, joined by `: `. A source whose message
/// the line already ends with (some errors print their source too) is said
/// once.
pub fn report(err: &(dyn Error + 'static)) -> String {
    let mut out = err.to_string();
    let mut source = err.source();
    while let Some(cause) = source {
        let cause_text = cause.to_string();
        if !out.ends_with(&cause_text) {
            out.push_str(": ");
            out.push_str(&cause_text);
        }
        source = cause.source();
    }
    out
}
