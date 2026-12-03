package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrOldDatabase reports a database these migrations didn't make: one from
// an older Meridian, whose schema was since folded into 0001, or not
// Meridian's at all. Nothing carries over, so Meridian refuses it rather than
// guess.
var ErrOldDatabase = errors.New("database is from an older Meridian; start with an empty data directory")

//go:embed migrations/*.sql
var migrationFiles embed.FS

type migration struct {
	version int
	name    string
	sql     string
}

// Migrate brings the database up to date. A database with tables but no
// meridian_migrations, or with a migration this Meridian doesn't know, is
// refused with ErrOldDatabase.
func Migrate(ctx context.Context, s *Store) error {
	migrations, err := loadMigrations()
	if err != nil {
		return err
	}
	known := map[int]bool{}
	for _, m := range migrations {
		known[m.version] = true
	}
	return s.WriteTx(ctx, func(tx *sql.Tx) error {
		var tables, ours int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE name = 'meridian_migrations')
			FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables, &ours); err != nil {
			return fmt.Errorf("look for an old schema: %w", err)
		}
		if tables > 0 && ours == 0 {
			return ErrOldDatabase
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS meridian_migrations (
			version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
			return fmt.Errorf("create meridian_migrations: %w", err)
		}
		applied := map[int]bool{}
		rows, err := tx.QueryContext(ctx, "SELECT version FROM meridian_migrations")
		if err != nil {
			return fmt.Errorf("read meridian_migrations: %w", err)
		}
		for rows.Next() {
			var v int
			if err := rows.Scan(&v); err != nil {
				rows.Close()
				return fmt.Errorf("read meridian_migrations: %w", err)
			}
			if !known[v] {
				rows.Close()
				return ErrOldDatabase
			}
			applied[v] = true
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return fmt.Errorf("read meridian_migrations: %w", err)
		}
		for _, m := range migrations {
			if applied[m.version] {
				continue
			}
			if _, err := tx.ExecContext(ctx, m.sql); err != nil {
				return fmt.Errorf("migration %s: %w", m.name, err)
			}
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO meridian_migrations (version, applied_at) VALUES (?, ?)",
				m.version, time.Now().UTC().Format(Layout)); err != nil {
				return fmt.Errorf("record migration %s: %w", m.name, err)
			}
		}
		return nil
	})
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
