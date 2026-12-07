//! A migration that stopped halfway runs again whole, which `IF NOT EXISTS` allows.

use std::collections::HashSet;

use meridian_proto::runtime::report;
use serde::Deserialize;

use super::{
    ClickHouseError, Client, Conn, Params, Retention, TABLE_CONTAINER_METRICS, TABLE_HOST_METRICS,
    TABLE_HTTP, TABLE_LOGS, TABLES, scrub, set,
};

struct Migration {
    version: u32,
    name: &'static str,
    sql: &'static str,
}

const MIGRATIONS: [Migration; 3] = [
    Migration {
        version: 1,
        name: "0001_tables.sql",
        sql: include_str!("migrations/0001_tables.sql"),
    },
    Migration {
        version: 2,
        name: "0002_http_trace.sql",
        sql: include_str!("migrations/0002_http_trace.sql"),
    },
    Migration {
        version: 3,
        name: "0003_drop_build_logs.sql",
        sql: include_str!("migrations/0003_drop_build_logs.sql"),
    },
];

const RAW_METRICS_DAYS: i64 = 7;

pub fn kept_days(table: &str, retention: Retention) -> i64 {
    match table {
        TABLE_LOGS | TABLE_HTTP => retention.event_days,
        TABLE_HOST_METRICS | TABLE_CONTAINER_METRICS => {
            retention.metrics_days.min(RAW_METRICS_DAYS)
        }
        _ => retention.metrics_days,
    }
}

impl Client {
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

    /// The TTL frees past days only on merge, so they are dropped to reclaim space now.
    pub(super) async fn retain(
        &self,
        conn: &Conn,
        retention: Retention,
    ) -> Result<(), ClickHouseError> {
        if retention.event_days < 1 || retention.metrics_days < 1 {
            return Err(ClickHouseError::Retention);
        }
        for table in TABLES {
            let days = kept_days(table, retention);
            let mut params = Params::new();
            set(&mut params, "days", days);
            let sql = format!(
                "ALTER TABLE {table} MODIFY TTL toDateTime(ts) + INTERVAL {{days:UInt32}} DAY \
                 SETTINGS materialize_ttl_after_modify = 0"
            );
            self.run(conn, &sql, &params)
                .await
                .map_err(|e| ClickHouseError::Ttl(table, Box::new(e)))?;
            self.drop_expired(conn, table, days).await;
        }
        Ok(())
    }

    /// A part with a zero `max_time` has no known times, so its day is never dropped.
    async fn drop_expired(&self, conn: &Conn, table: &'static str, days: i64) {
        #[derive(Deserialize)]
        struct Day {
            id: String,
        }
        let mut params = Params::new();
        set(&mut params, "table", table);
        set(&mut params, "days", days);
        let expired = match self
            .read_rows::<Day>(
                conn,
                "SELECT partition_id AS id FROM system.parts
                 WHERE database = currentDatabase() AND table = {table:String} AND active
                 GROUP BY partition_id
                 HAVING min(max_time) > toDateTime(0)
                    AND max(max_time) < now() - INTERVAL {days:UInt32} DAY",
                &params,
            )
            .await
        {
            Ok(expired) => expired,
            Err(err) => {
                let error = scrub(&report(&err), &conn.password);
                tracing::warn!(table, error, "ClickHouse: find expired days");
                return;
            }
        };
        for day in expired {
            let mut id = Params::new();
            set(&mut id, "id", day.id.as_str());
            if let Err(err) = self
                .run(
                    conn,
                    &format!("ALTER TABLE {table} DROP PARTITION ID {{id:String}}"),
                    &id,
                )
                .await
            {
                let error = scrub(&report(&err), &conn.password);
                tracing::warn!(
                    table,
                    partition = day.id.as_str(),
                    error,
                    "ClickHouse: drop an expired day; it goes when its old TTL runs out"
                );
            }
        }
    }
}
