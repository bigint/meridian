//! The explorer's reads: a source, a few filters and a search over a range,
//! answered as a page of rows and a histogram.
//!
//! [`compile`] turns the filters into parameterised ClickHouse SQL: every
//! value reaches ClickHouse as a query parameter (`{p0:String}`), and the
//! SQL text holds only table and column names from [`fields`]. [`run`]
//! reads a page of rows and the histogram with it.

mod compile;
mod cursor;
mod fields;
mod run;
mod sql;

use std::fmt;

pub use compile::{DEFAULT_LIMIT, MAX_LIMIT, Page};
pub use fields::{Filters, Level, Source, StatusClass, Stream};
pub use run::{Answer, Bucket, HISTOGRAM_BARS, MAX_AHEAD, Request, RunError, run};

/// What kind of problem a request has.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Code {
    /// The range can't be read.
    Range,
    /// The cursor or limit is wrong.
    Page,
    /// The read hit one of ClickHouse's limits.
    Limit,
}

impl Code {
    pub fn as_str(self) -> &'static str {
        match self {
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

/// A request that can't be answered.
#[derive(Clone, Debug, PartialEq, Eq, thiserror::Error)]
#[error("{code}: {message}")]
pub struct Error {
    pub code: Code,
    pub message: String,
}

impl Error {
    pub(crate) fn request(code: Code, message: impl Into<String>) -> Self {
        Self {
            code,
            message: message.into(),
        }
    }
}
