//! The history's schema and how long it keeps data. Migrations are applied
//! in order, each statement by itself, and recorded in `meridian_schema`
//! once their last statement has run; a migration that stopped halfway runs
//! again whole, which its `IF NOT EXISTS` statements allow.

use std::collections::HashSet;

use meridian_proto::runtime::report;
use serde::Deserialize;

use super::{
    ClickHouseError, Client, Conn, Params, Retention, TABLE_CONTAINER_METRICS, TABLE_HOST_METRICS,
    TABLE_HTTP, TABLE_LOGS, TABLES, scrub, set,
};

/// One file of the schema.
struct Migration {
    version: u32,
    name: &'static str,
    sql: &'static str,
}

/// The schema, oldest first.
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

/// The longest raw host and container metrics are kept: the `_1m` tables
/// keep them longer.
const RAW_METRICS_DAYS: i64 = 7;

/// How many days `table` keeps, as retention sets it: events their days,
/// raw metrics the lesser of a week and the metrics days, the `_1m` tables
/// the metrics days.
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

    /// Sets each table's TTL to its [`kept_days`], then drops the days that
    /// are already past it. The TTL alone frees nothing now: ClickHouse
    /// drops what expired only as it merges, without rewriting parts, and a
    /// past day's partition is merged already, its parts keeping the TTL
    /// they were written with. So after a shorter retention the old days
    /// would stay on disk, and readable, until the old TTL ran out. Dropping
    /// them only reclaims that space sooner, so a day that can't be dropped
    /// is logged and left to its old TTL.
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

    /// Drops `table`'s days whose every row is older than `days` before
    /// now, as the TTL counts. Tables are partitioned by day, so each is
    /// one cheap `DROP PARTITION`, however many rows it holds. A part's
    /// `max_time` is its newest `ts`, an instant, so no time zone shifts
    /// which days go. A part ClickHouse knows no times for has a zero
    /// `max_time`, which would read as long expired, so a day with one is
    /// never dropped: it is left to its TTL. What fails is logged:
    /// ClickHouse may refuse a day over its `max_partition_size_to_drop`, or
    /// a login without the grant.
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
