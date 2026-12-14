package clickhouse

// Every statement is IF NOT EXISTS, so the schema runs whole on every start.

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"strings"
)

//go:embed schema.sql
var schema string

// The raw metrics tables keep at most a week; their minute rollups keep the rest.
const rawMetricsDays = 7

// KeptDays is how many days table keeps under retention.
func KeptDays(table string, retention Retention) int64 {
	switch table {
	case TableLogs, TableHTTP:
		return retention.EventDays
	case TableHostMetrics, TableContainerMetrics:
		return min(retention.MetricsDays, rawMetricsDays)
	default:
		return retention.MetricsDays
	}
}

func (c *Client) makeTables(ctx context.Context) error {
	for _, statement := range strings.Split(schema, ";\n") {
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if err := c.run(ctx, false, statement, Params{}); err != nil {
			return err
		}
	}
	return nil
}

// retain sets each table's TTL. The TTL frees past days only on merge, so they are dropped to
// reclaim space now.
func (c *Client) retain(ctx context.Context, retention Retention) error {
	for _, table := range tables {
		days := KeptDays(table, retention)
		params := Params{"days": days}
		sql := "ALTER TABLE " + table + " MODIFY TTL toDateTime(ts) + INTERVAL {days:UInt32} DAY " +
			"SETTINGS materialize_ttl_after_modify = 0"
		if err := c.run(ctx, false, sql, params); err != nil {
			return fmt.Errorf("set the TTL of %s: %w", table, err)
		}
		c.dropExpired(ctx, table, days)
	}
	return nil
}

// dropExpired: a part with a zero max_time has no known times, so its day is never dropped.
func (c *Client) dropExpired(ctx context.Context, table string, days int64) {
	type day struct {
		ID string `json:"id"`
	}
	params := Params{"table": table, "days": days}
	password := c.config.Password
	var expired []day
	err := c.read(ctx, false, `SELECT partition_id AS id FROM system.parts
                 WHERE database = currentDatabase() AND table = {table:String} AND active
                 GROUP BY partition_id
                 HAVING min(max_time) > toDateTime(0)
                    AND max(max_time) < now() - INTERVAL {days:UInt32} DAY`, params, &expired)
	if err != nil {
		slog.Warn("ClickHouse: find expired days", "table", table, "error", scrub(err.Error(), password))
		return
	}
	for _, d := range expired {
		id := Params{"id": d.ID}
		drop := "ALTER TABLE " + table + " DROP PARTITION ID {id:String}"
		if err := c.run(ctx, false, drop, id); err != nil {
			slog.Warn("ClickHouse: drop an expired day; it goes when its old TTL runs out",
				"table", table, "partition", d.ID, "error", scrub(err.Error(), password))
		}
	}
}
