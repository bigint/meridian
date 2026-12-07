//! A migration that stopped halfway runs again whole, which `IF NOT EXISTS` allows.

use std::collections::HashSet;

use clickhouse::Row;
use meridian_proto::runtime::report;
use serde::Deserialize;

use super::{
    ClickHouseError, Client, Params, Retention, TABLE_CONTAINER_METRICS, TABLE_HOST_METRICS,
    TABLE_HTTP, TABLE_LOGS, TABLES, read, run, scrub, set,
};

struct Migration {
    version: u32,
    name: &'static str,
    sql: &'static str,
}

const MIGRATIONS: [Migration; 5] = [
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
    Migration {
        version: 4,
        name: "0004_http_split.sql",
        sql: include_str!("migrations/0004_http_split.sql"),
    },
    Migration {
        version: 5,
        name: "0005_ttl_only_drop_parts.sql",
        sql: include_str!("migrations/0005_ttl_only_drop_parts.sql"),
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
    pub(super) async fn migrate(&self) -> Result<bool, ClickHouseError> {
        #[derive(Row, Deserialize)]
        struct Applied {
            version: u32,
        }
        let db = &self.inner.db;
        let none = Params::new();
        run(
            db,
            "CREATE TABLE IF NOT EXISTS meridian_schema
             (version UInt32, applied_at DateTime) ENGINE = MergeTree ORDER BY version",
            &none,
        )
        .await
        .map_err(|e| e.within("create meridian_schema"))?;
        let applied: HashSet<u32> =
            read::<Applied>(db, "SELECT version FROM meridian_schema", &none)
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
                run(db, statement, &none).await.map_err(failed)?;
            }
            let mut version = Params::new();
            set(&mut version, "v", migration.version);
            run(
                db,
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
    pub(super) async fn retain(&self, retention: Retention) -> Result<(), ClickHouseError> {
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
            run(&self.inner.db, &sql, &params)
                .await
                .map_err(|e| ClickHouseError::Ttl(table, Box::new(e)))?;
            self.drop_expired(table, days).await;
        }
        Ok(())
    }

    /// A part with a zero `max_time` has no known times, so its day is never dropped.
    async fn drop_expired(&self, table: &'static str, days: i64) {
        #[derive(Row, Deserialize)]
        struct Day {
            id: String,
        }
        let mut params = Params::new();
        set(&mut params, "table", table);
        set(&mut params, "days", days);
        let db = &self.inner.db;
        let password = &self.conn().password;
        let expired = match read::<Day>(
            db,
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
                let error = scrub(&report(&err), password);
                tracing::warn!(table, error, "ClickHouse: find expired days");
                return;
            }
        };
        for day in expired {
            let mut id = Params::new();
            set(&mut id, "id", day.id.as_str());
            let drop = format!("ALTER TABLE {table} DROP PARTITION ID {{id:String}}");
            if let Err(err) = run(db, &drop, &id).await {
                let error = scrub(&report(&err), password);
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
