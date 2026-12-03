package clickhouse

import (
	"context"
	"fmt"
)

// Retention is how many days each kind of data is kept.
type Retention struct{ EventDays, MetricsDays int }

// rawMetricsDays is how long raw host and container metrics are kept, at most.
const rawMetricsDays = 7

// ApplyRetention sets each table's TTL: the events tables to EventDays, the
// raw metrics to the lesser of 7 and MetricsDays, and the _1m tables to
// MetricsDays. ClickHouse drops expired data as it merges.
func (c *Client) ApplyRetention(ctx context.Context, r Retention) error {
	conn, gen, err := c.active()
	if err != nil {
		return err
	}
	return c.note(gen, c.applyRetention(ctx, conn, r))
}

func (c *Client) applyRetention(ctx context.Context, conn Conn, r Retention) error {
	if r.EventDays < 1 || r.MetricsDays < 1 {
		return fmt.Errorf("retention must be at least a day: %+v", r)
	}
	days := map[string]int{
		TableLogs: r.EventDays, TableBuildLogs: r.EventDays, TableHTTP: r.EventDays,
		TableHostMetrics:        min(rawMetricsDays, r.MetricsDays),
		TableContainerMetrics:   min(rawMetricsDays, r.MetricsDays),
		TableHostMetrics1m:      r.MetricsDays,
		TableContainerMetrics1m: r.MetricsDays,
		TableHTTP1m:             r.MetricsDays,
	}
	for _, table := range tables {
		if err := c.exec(ctx, conn, "ALTER TABLE "+table+" MODIFY TTL toDateTime(ts) + INTERVAL {days:UInt32} DAY SETTINGS materialize_ttl_after_modify = 0",
			map[string]any{"days": days[table]}); err != nil {
			return fmt.Errorf("set the TTL of %s: %w", table, err)
		}
	}
	return nil
}
