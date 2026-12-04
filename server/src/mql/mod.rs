//! MQL, the explorer's row language: a source, an optional filter in braces
//! and search words, as in
//!
//! ```text
//! logs{service=api (level=warn or level=error)} "checkout failed"
//! ```
//!
//! The front end is the usual one: [`lexer`] splits a query into spanned
//! tokens, [`parser`] reads them into a [`Query`] whose comparisons already
//! hold typed values, and [`compile`] turns that into parameterised
//! ClickHouse SQL. [`run`] reads a page of rows and a histogram with it.
//!
//! Every value reaches ClickHouse as a query parameter (`{p0:String}`); the
//! SQL text holds only table and column names from [`fields`], picked by
//! field names the parser already checked. Errors carry the code, the
//! message and the byte offset the explorer shows, worded as they have
//! always been.

mod compile;
mod cursor;
mod fields;
mod lexer;
mod parser;
mod quote;
mod regex;
mod run;
mod sql;
mod unicode;
mod value;

use std::fmt;

pub use compile::{DEFAULT_LIMIT, MAX_LIMIT, Page, Plan, Scope};
pub use cursor::Cursor;
pub use fields::Source;
pub use parser::{MAX_DEPTH, MAX_QUERY_BYTES, MAX_TERMS, MAX_WORDS, Query, parse};
pub use run::{Answer, Bucket, HISTOGRAM_BARS, MAX_AHEAD, Request, RunError, run};

/// What kind of problem a query or request has; the explorer shows the code
/// beside the message.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Code {
    /// The query isn't written in the grammar.
    Parse,
    /// The source isn't one there is.
    UnknownSource,
    /// The source has no such field.
    UnknownField,
    /// A value a field can't take.
    BadValue,
    /// Grammar that is planned and not built.
    NotSupportedYet,
    /// The range can't be read.
    Range,
    /// The cursor or limit is wrong.
    Page,
    /// The query hit one of ClickHouse's limits.
    Limit,
}

impl Code {
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Parse => "E_PARSE",
            Self::UnknownSource => "E_UNKNOWN_SOURCE",
            Self::UnknownField => "E_UNKNOWN_FIELD",
            Self::BadValue => "E_BAD_VALUE",
            Self::NotSupportedYet => "E_NOT_SUPPORTED_YET",
            Self::Range => "E_RANGE",
            Self::Page => "E_PAGE",
            Self::Limit => "E_LIMIT",
        }
    }
}

impl fmt::Display for Code {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.as_str())
    }
}

/// A query that can't be run as written, or a request that can't be
/// answered. `pos` is the byte offset in the query it is about, or `None`
/// when it isn't about the query's text (a range, a cursor, a limit).
#[derive(Clone, Debug, PartialEq, Eq, thiserror::Error)]
#[error("{code}: {message}")]
pub struct Error {
    pub code: Code,
    pub message: String,
    pub pos: Option<usize>,
}

impl Error {
    /// An error about the query's text at byte `pos`.
    pub(crate) fn at(code: Code, pos: usize, message: impl Into<String>) -> Self {
        Self {
            code,
            message: message.into(),
            pos: Some(pos),
        }
    }

    /// An error about the request rather than the query's text.
    pub(crate) fn request(code: Code, message: impl Into<String>) -> Self {
        Self {
            code,
            message: message.into(),
            pos: None,
        }
    }
}
