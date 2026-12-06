//! What the history holds, for Settings, and emptying it.

use std::collections::HashMap;

use serde::Deserialize;

use super::{ClickHouseError, Client, Params, TABLES, set};

/// What one table holds now.
#[derive(Clone, Debug)]
pub struct TableStats {
    pub table: &'static str,
    pub rows: u64,
    /// On disk.
    pub bytes: u64,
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
        }
        #[derive(Deserialize)]
        struct Version {
            version: String,
        }
        let mut params = Params::new();
        set(&mut params, "tables", TABLES.as_slice());
        let parts: Vec<Part> = self
            .query(
                "SELECT table, sum(rows) AS rows, sum(bytes_on_disk) AS bytes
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
            let (rows, bytes) = by_table
                .remove(table)
                .map_or((0, 0), |part| (part.rows, part.bytes));
            out.push(TableStats { table, rows, bytes });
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
