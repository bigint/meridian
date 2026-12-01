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

// The schema_migrations versions a v0.1 database can be at to be upgraded:
// v0.1.8's, the last v0.1 release, and the one main reached after it, which
// added projects.checked_at and projects.sync_error.
const (
	V018Version      = "20261128120000"
	LastRailsVersion = "20261130120000"
)

// OldestRelease is the release a database must be from to be upgraded.
const OldestRelease = "v0.1.8"

// ErrOlderRails reports a v0.1 database from before OldestRelease.
var ErrOlderRails = errors.New("database is from an older Meridian")

// catchUpV018 brings a v0.1.8 database to LastRailsVersion. Nobody knows when
// a project was last read, so counting from now gives the first sync after the
// upgrade time to run before the board says Meridian can't read it.
const catchUpV018 = `ALTER TABLE projects ADD COLUMN checked_at datetime(6);
ALTER TABLE projects ADD COLUMN sync_error varchar;
UPDATE projects SET checked_at = ?;`

// ErrNewerDatabase reports a database written by a Meridian newer than this
// server knows: a downgrade, which would lose what that version added.
var ErrNewerDatabase = errors.New("database is from a newer Meridian than this server knows")

//go:embed migrations/*.sql
var migrationFiles embed.FS

type migration struct {
	version int
	name    string
	sql     string
}

// Migrate brings the database up to date. A v0.1 database, which has a
// schema_migrations table, is adopted: from v0.1.8 it first gets the one
// change it lacks, then its schema is migration 1, so that migration is
// recorded without running. Its other tables are left alone.
func Migrate(ctx context.Context, s *Store) error {
	migrations, err := loadMigrations()
	if err != nil {
		return err
	}
	return s.WriteTx(ctx, func(tx *sql.Tx) error {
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
			applied[v] = true
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return fmt.Errorf("read meridian_migrations: %w", err)
		}

		adopt := false
		if len(applied) == 0 {
			if adopt, err = isRailsDatabase(ctx, tx); err != nil {
				return err
			}
		}
		for _, m := range migrations {
			if applied[m.version] {
				continue
			}
			if !(adopt && m.version == 1) {
				if _, err := tx.ExecContext(ctx, m.sql); err != nil {
					return fmt.Errorf("migration %s: %w", m.name, err)
				}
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

// isRailsDatabase reports whether tx sees a v0.1 database, brings one from
// v0.1.8 up to LastRailsVersion, and errors with ErrOlderRails or
// ErrNewerDatabase for any other.
func isRailsDatabase(ctx context.Context, tx *sql.Tx) (bool, error) {
	var n int
	if err := tx.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'").Scan(&n); err != nil {
		return false, fmt.Errorf("look for schema_migrations: %w", err)
	}
	if n == 0 {
		return false, nil
	}
	var newest sql.NullString
	if err := tx.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&newest); err != nil {
		return false, fmt.Errorf("read schema_migrations: %w", err)
	}
	// Versions are fixed-width timestamps, so string order is time order.
	if !newest.Valid || newest.String < V018Version {
		return false, fmt.Errorf("%w (at %q, need %s): upgrade to %s first",
			ErrOlderRails, newest.String, V018Version, OldestRelease)
	}
	if newest.String == V018Version {
		if _, err := tx.ExecContext(ctx, catchUpV018, time.Now().UTC().Format(Layout)); err != nil {
			return false, fmt.Errorf("bring the %s database up to date: %w", OldestRelease, err)
		}
		return true, nil
	}
	if newest.String > LastRailsVersion {
		return false, fmt.Errorf("%w (at %q, newest known %s)", ErrNewerDatabase, newest.String, LastRailsVersion)
	}
	return true, nil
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
