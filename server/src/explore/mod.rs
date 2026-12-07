//! Every value reaches ClickHouse as a query parameter; the SQL text holds only names from [`fields`].

mod compile;
mod cursor;
mod fields;
mod run;
mod sql;

pub use run::{RunError, run};
