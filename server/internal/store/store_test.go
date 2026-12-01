package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func pragma(t *testing.T, s *Store, name string) string {
	t.Helper()
	var v string
	if err := s.ReadDB().QueryRow("PRAGMA " + name).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestOpenIsWALWithOneWriter(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.sqlite3")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if got := pragma(t, s, "journal_mode"); got != "wal" {
		t.Fatalf("journal_mode = %s", got)
	}
	if got := pragma(t, s, "foreign_keys"); got != "1" {
		t.Fatalf("foreign_keys = %s", got)
	}
	if got := pragma(t, s, "busy_timeout"); got != "5000" {
		t.Fatalf("busy_timeout = %s", got)
	}
	if err := s.Ping(ctx); err != nil {
		t.Fatal(err)
	}

	if err := s.WriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TABLE t (id INTEGER)")
		return err
	}); err != nil {
		t.Fatal(err)
	}

	boom := errors.New("boom")
	err = s.WriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO t VALUES (1)"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	var n int
	if err := s.ReadDB().QueryRow("SELECT COUNT(*) FROM t").Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows = %d, err = %v (want rollback)", n, err)
	}
}

func TestOpenExistingFile(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "existing.sqlite3")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TABLE t (id INTEGER); INSERT INTO t VALUES (7)")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var id int
	if err := s.ReadDB().QueryRow("SELECT id FROM t").Scan(&id); err != nil || id != 7 {
		t.Fatalf("id = %d, err = %v", id, err)
	}
}
