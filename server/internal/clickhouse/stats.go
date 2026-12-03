package clickhouse

import (
	"context"
	"fmt"
	"time"
)

// TableStats is what one table holds now.
type TableStats struct {
	Table  string
	Rows   uint64
	Bytes  uint64    // on disk
	Oldest time.Time // the day of its oldest data; zero when it is empty
}

// Stats is each table's size, in the order of the Table constants, and the
// server's version. It reads active parts, so rows ClickHouse has yet to
// merge away may still count.
func (c *Client) Stats(ctx context.Context) ([]TableStats, string, error) {
	var parts []struct {
		Table     string `json:"table"`
		Rows      uint64 `json:"rows"`
		Bytes     uint64 `json:"bytes"`
		Partition string `json:"oldest"`
	}
	if err := c.Query(ctx, `SELECT table, sum(rows) AS rows, sum(bytes_on_disk) AS bytes, min(partition) AS oldest
		FROM system.parts
		WHERE database = currentDatabase() AND active AND table IN {tables:Array(String)}
		GROUP BY table`, map[string]any{"tables": tables}, &parts); err != nil {
		return nil, "", err
	}
	var version []struct {
		Version string `json:"version"`
	}
	if err := c.Query(ctx, "SELECT version() AS version", nil, &version); err != nil {
		return nil, "", err
	}
	byTable := map[string]TableStats{}
	for _, p := range parts {
		s := TableStats{Table: p.Table, Rows: p.Rows, Bytes: p.Bytes}
		if p.Rows > 0 {
			day, err := time.Parse("2006-01-02", p.Partition)
			if err != nil {
				return nil, "", fmt.Errorf("clickhouse: partition %q of %s: %w", p.Partition, p.Table, err)
			}
			s.Oldest = day
		}
		byTable[p.Table] = s
	}
	out := make([]TableStats, 0, len(tables))
	for _, t := range tables {
		s, ok := byTable[t]
		if !ok {
			s = TableStats{Table: t}
		}
		out = append(out, s)
	}
	v := ""
	if len(version) > 0 {
		v = version[0].Version
	}
	return out, v, nil
}

// Truncate empties every table, keeping the schema.
func (c *Client) Truncate(ctx context.Context) error {
	conn, gen, err := c.active()
	if err != nil {
		return err
	}
	for _, table := range tables {
		if err := c.note(gen, c.exec(ctx, conn, "TRUNCATE TABLE "+table, nil)); err != nil {
			return fmt.Errorf("truncate %s: %w", table, err)
		}
	}
	return nil
}
