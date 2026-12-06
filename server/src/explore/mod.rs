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

pub use run::{RunError, run};
