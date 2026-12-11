//! Every statement is `IF NOT EXISTS`, so the schema runs whole on every start.

use clickhouse::Row;
use meridian_proto::runtime::report;
use serde::Deserialize;

use super::{
    ClickHouseError, Client, Params, Retention, TABLE_CONTAINER_METRICS, TABLE_HOST_METRICS,
    TABLE_HTTP, TABLE_LOGS, TABLES, read, run, scrub, set,
};

const SCHEMA: &str = include_str!("schema.sql");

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
    pub(super) async fn make_tables(&self) -> Result<(), ClickHouseError> {
        let none = Params::new();
        for statement in SCHEMA.split(";\n").filter(|s| !s.trim().is_empty()) {
            run(&self.inner.db, statement, &none).await?;
        }
        Ok(())
    }

    /// The TTL frees past days only on merge, so they are dropped to reclaim space now.
    pub(super) async fn retain(&self, retention: Retention) -> Result<(), ClickHouseError> {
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
                .map_err(|e| e.within(format!("set the TTL of {table}")))?;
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
