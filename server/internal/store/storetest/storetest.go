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

// NewWithUser returns a migrated store with one user, Ada, and a session
// (testdata/user.sql).
func NewWithUser(t testing.TB) *store.Store {
	t.Helper()
	return seeded(t, "user.sql")
}

// NewSeeded returns a migrated store with a small world in it: Ada, a
// project, four services placed on five servers, and their deployments
// (testdata/seeded.sql).
func NewSeeded(t testing.TB) *store.Store {
	t.Helper()
	return seeded(t, "seeded.sql")
}

func seeded(t testing.TB, name string) *store.Store {
	t.Helper()
	st := NewMigrated(t)
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("storetest: cannot locate source file")
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(string(b))
		return err
	}); err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return st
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
