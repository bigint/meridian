package clickhouse

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type migration struct {
	version int
	name    string
	sql     string
}

// migrate applies the migrations not yet in meridian_schema, in order, each
// statement by itself, and records each file after its last statement. It
// goes around the ready gate: it is what makes the client ready.
func (c *Client) migrate(ctx context.Context, conn Conn) error {
	migrations, err := loadMigrations()
	if err != nil {
		return err
	}
	if err := c.exec(ctx, conn, `CREATE TABLE IF NOT EXISTS meridian_schema
		(version UInt32, applied_at DateTime) ENGINE = MergeTree ORDER BY version`, nil); err != nil {
		return fmt.Errorf("create meridian_schema: %w", err)
	}
	var rows []struct {
		Version uint32 `json:"version"`
	}
	if err := c.query(ctx, conn, "SELECT version FROM meridian_schema", nil, &rows); err != nil {
		return fmt.Errorf("read meridian_schema: %w", err)
	}
	applied := map[int]bool{}
	for _, r := range rows {
		applied[int(r.Version)] = true
	}
	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		for _, stmt := range strings.Split(m.sql, ";\n") {
			if strings.TrimSpace(stmt) == "" {
				continue
			}
			if err := c.exec(ctx, conn, stmt, nil); err != nil {
				return fmt.Errorf("migration %s: %w", m.name, err)
			}
		}
		if err := c.exec(ctx, conn, "INSERT INTO meridian_schema (version, applied_at) VALUES ({v:UInt32}, now())",
			map[string]any{"v": m.version}); err != nil {
			return fmt.Errorf("record migration %s: %w", m.name, err)
		}
		c.log.Info("ClickHouse migrated", "migration", m.name)
	}
	return nil
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	var out []migration
	for _, e := range entries {
		prefix, _, ok := strings.Cut(e.Name(), "_")
		v, convErr := strconv.Atoi(prefix)
		if !ok || convErr != nil {
			return nil, fmt.Errorf("migration %q: name must start with a number and an underscore", e.Name())
		}
		b, err := migrationFiles.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", e.Name(), err)
		}
		out = append(out, migration{version: v, name: e.Name(), sql: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}
