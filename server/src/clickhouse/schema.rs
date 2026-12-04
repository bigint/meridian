//! The history's schema and how long it keeps data. Migrations are applied
//! in order, each statement by itself, and recorded in `meridian_schema`
//! once their last statement has run; a migration that stopped halfway runs
//! again whole, which its `IF NOT EXISTS` statements allow.

use std::collections::HashSet;

use serde::Deserialize;

use super::{
    ClickHouseError, Client, Conn, Params, Retention, TABLE_BUILD_LOGS, TABLE_CONTAINER_METRICS,
    TABLE_HOST_METRICS, TABLE_HTTP, TABLE_LOGS, TABLES, set,
};

/// One file of the schema.
struct Migration {
    version: u32,
    name: &'static str,
    sql: &'static str,
}

/// The schema, oldest first.
const MIGRATIONS: [Migration; 1] = [Migration {
    version: 1,
    name: "0001_tables.sql",
    sql: include_str!("migrations/0001_tables.sql"),
}];

/// The longest raw host and container metrics are kept: the `_1m` tables
/// keep them longer.
const RAW_METRICS_DAYS: i64 = 7;

/// How many days `table` keeps, as retention sets it: events their days,
/// raw metrics the lesser of a week and the metrics days, the `_1m` tables
/// the metrics days.
pub fn kept_days(table: &str, retention: Retention) -> i64 {
    match table {
        TABLE_LOGS | TABLE_BUILD_LOGS | TABLE_HTTP => retention.event_days,
        TABLE_HOST_METRICS | TABLE_CONTAINER_METRICS => {
            retention.metrics_days.min(RAW_METRICS_DAYS)
        }
        _ => retention.metrics_days,
    }
}

impl Client {
    /// Applies the migrations `conn`'s database hasn't had, and says
    /// whether there were any.
    pub(super) async fn migrate(&self, conn: &Conn) -> Result<bool, ClickHouseError> {
        #[derive(Deserialize)]
        struct Applied {
            version: u32,
        }
        let none = Params::new();
        self.run(
            conn,
            "CREATE TABLE IF NOT EXISTS meridian_schema
             (version UInt32, applied_at DateTime) ENGINE = MergeTree ORDER BY version",
            &none,
        )
        .await
        .map_err(|e| e.within("create meridian_schema"))?;
        let applied: HashSet<u32> = self
            .read_rows::<Applied>(conn, "SELECT version FROM meridian_schema", &none)
            .await
            .map_err(|e| e.within("read meridian_schema"))?
            .into_iter()
            .map(|row| row.version)
            .collect();
        let mut migrated = false;
        for migration in MIGRATIONS.iter().filter(|m| !applied.contains(&m.version)) {
            migrated = true;
            let failed =
                |e: ClickHouseError| ClickHouseError::Migration(migration.name, Box::new(e));
            for statement in migration.sql.split(";\n").filter(|s| !s.trim().is_empty()) {
                self.run(conn, statement, &none).await.map_err(failed)?;
            }
            let mut version = Params::new();
            set(&mut version, "v", migration.version);
            self.run(
                conn,
                "INSERT INTO meridian_schema (version, applied_at) VALUES ({v:UInt32}, now())",
                &version,
            )
            .await
            .map_err(failed)?;
            tracing::info!(migration = migration.name, "ClickHouse migrated");
        }
        Ok(migrated)
    }

    /// Sets each table's TTL to its [`kept_days`]. ClickHouse drops what
    /// expired as it merges, without rewriting parts now.
    pub(super) async fn retain(
        &self,
        conn: &Conn,
        retention: Retention,
    ) -> Result<(), ClickHouseError> {
        if retention.event_days < 1 || retention.metrics_days < 1 {
            return Err(ClickHouseError::Retention);
        }
        for table in TABLES {
            let mut params = Params::new();
            set(&mut params, "days", kept_days(table, retention));
            let sql = format!(
                "ALTER TABLE {table} MODIFY TTL toDateTime(ts) + INTERVAL {{days:UInt32}} DAY \
                 SETTINGS materialize_ttl_after_modify = 0"
            );
            self.run(conn, &sql, &params)
                .await
                .map_err(|e| ClickHouseError::Ttl(table, Box::new(e)))?;
        }
        Ok(())
    }
}
