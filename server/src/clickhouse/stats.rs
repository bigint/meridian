//! What the history holds, for Settings, and emptying it.

use std::collections::HashMap;

use serde::Deserialize;
use time::macros::format_description;
use time::{Date, OffsetDateTime};

use super::{ClickHouseError, Client, Params, TABLES, set};

/// What one table holds now.
#[derive(Clone, Debug)]
pub struct TableStats {
    pub table: &'static str,
    pub rows: u64,
    /// On disk.
    pub bytes: u64,
    /// The day of its oldest data; `None` while it is empty.
    pub oldest: Option<OffsetDateTime>,
}

impl Client {
    /// Each table's size, in the order of [`TABLES`], and the server's
    /// version. It reads active parts, so rows ClickHouse has yet to merge
    /// away may still count.
    pub async fn stats(&self) -> Result<(Vec<TableStats>, String), ClickHouseError> {
        #[derive(Deserialize)]
        struct Part {
            table: String,
            rows: u64,
            bytes: u64,
            oldest: String,
        }
        #[derive(Deserialize)]
        struct Version {
            version: String,
        }
        let mut params = Params::new();
        set(&mut params, "tables", TABLES.as_slice());
        let parts: Vec<Part> = self
            .query(
                "SELECT table, sum(rows) AS rows, sum(bytes_on_disk) AS bytes, min(partition) AS oldest
                 FROM system.parts
                 WHERE database = currentDatabase() AND active AND table IN {tables:Array(String)}
                 GROUP BY table",
                &params,
            )
            .await?;
        let version = self
            .query::<Version>("SELECT version() AS version", &Params::new())
            .await?
            .into_iter()
            .next()
            .map_or_else(String::new, |v| v.version);
        let mut by_table: HashMap<String, Part> =
            parts.into_iter().map(|p| (p.table.clone(), p)).collect();
        let mut out = Vec::with_capacity(TABLES.len());
        for table in TABLES {
            let mut stats = TableStats {
                table,
                rows: 0,
                bytes: 0,
                oldest: None,
            };
            if let Some(part) = by_table.remove(table) {
                stats.rows = part.rows;
                stats.bytes = part.bytes;
                if part.rows > 0 {
                    // Tables are partitioned by day, so a partition is a date.
                    let day =
                        Date::parse(&part.oldest, format_description!("[year]-[month]-[day]"))
                            .map_err(|_| ClickHouseError::Partition {
                                table: part.table,
                                partition: part.oldest,
                            })?;
                    stats.oldest = Some(day.midnight().assume_utc());
                }
            }
            out.push(stats);
        }
        Ok((out, version))
    }

    /// Empties every table, keeping the schema.
    pub async fn truncate(&self) -> Result<(), ClickHouseError> {
        for table in TABLES {
            self.exec(&format!("TRUNCATE TABLE {table}"), &Params::new())
                .await
                .map_err(|e| ClickHouseError::Truncate(table, Box::new(e)))?;
        }
        Ok(())
    }
}
