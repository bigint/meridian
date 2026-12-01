// Package storetest opens throwaway databases for tests in other packages.
package storetest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/bigint/meridian/server/internal/store"
)

// NewMigrated returns an empty, migrated store in a temporary directory.
func NewMigrated(t testing.TB) *store.Store {
	t.Helper()
	return open(t, filepath.Join(t.TempDir(), "meridian.sqlite3"))
}

// NewFromV01 returns a store holding a database v0.1 wrote
// (testdata/v01.sql), migrated the way a real upgrade is.
func NewFromV01(t testing.TB) *store.Store {
	t.Helper()
	return fromDump(t, "v01.sql")
}

// NewFromV01Synced returns a store holding a database in which v0.1
// synced a project (testdata/v01_synced.sql), migrated the way a real
// upgrade is.
func NewFromV01Synced(t testing.TB) *store.Store {
	t.Helper()
	return fromDump(t, "v01_synced.sql")
}

func fromDump(t testing.TB, name string) *store.Store {
	t.Helper()
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("storetest: cannot locate source file")
	}
	dump, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "meridian.sqlite3")
	// The dump carries its own BEGIN and COMMIT, so it cannot run in WriteTx.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, execErr := raw.Exec(string(dump))
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if execErr != nil {
		t.Fatalf("load %s: %v", name, execErr)
	}
	return open(t, path)
}

func open(t testing.TB, path string) *store.Store {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := store.Migrate(ctx, s); err != nil {
		t.Fatal(err)
	}
	return s
}
