package clickhouse

import (
	"context"
	"fmt"
)

// TableStats is a table's rows and bytes on disk.
type TableStats struct {
	Table string
	Rows  int64
	Bytes int64
}

// Stats reads active parts, so rows not yet merged away may still count. The string is
// ClickHouse's version.
func (c *Client) Stats(ctx context.Context) ([]TableStats, string, error) {
	type part struct {
		Table string `json:"table"`
		Rows  int64  `json:"rows"`
		Bytes int64  `json:"bytes"`
	}
	type version struct {
		Version string `json:"version"`
	}
	params := Params{"tables": tables[:]}
	var parts []part
	err := c.Query(ctx, `SELECT table, sum(rows) AS rows, sum(bytes_on_disk) AS bytes
                 FROM system.parts
                 WHERE database = currentDatabase() AND active AND table IN {tables:Array(String)}
                 GROUP BY table`, params, &parts)
	if err != nil {
		return nil, "", err
	}
	var versions []version
	if err := c.Query(ctx, "SELECT version() AS version", Params{}, &versions); err != nil {
		return nil, "", err
	}
	about := ""
	if len(versions) > 0 {
		about = versions[0].Version
	}
	byTable := make(map[string]part, len(parts))
	for _, p := range parts {
		byTable[p.Table] = p
	}
	out := make([]TableStats, 0, len(tables))
	for _, table := range tables {
		p := byTable[table]
		out = append(out, TableStats{Table: table, Rows: p.Rows, Bytes: p.Bytes})
	}
	return out, about, nil
}

// Truncate empties every history table, keeping the schema.
func (c *Client) Truncate(ctx context.Context) error {
	if err := c.active(); err != nil {
		return err
	}
	for _, table := range tables {
		if err := c.note(c.run(ctx, false, "TRUNCATE TABLE "+table, Params{})); err != nil {
			return fmt.Errorf("truncate %s: %w", table, err)
		}
	}
	return nil
}
