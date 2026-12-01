package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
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

func TestWriteTxPanicFreesTheWriter(t *testing.T) {
	s := openTemp(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("fn's panic didn't reach the caller")
			}
		}()
		_ = s.WriteTx(context.Background(), func(tx *sql.Tx) error { panic("boom") })
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.WriteTx(ctx, func(tx *sql.Tx) error { return nil }); err != nil {
		t.Fatalf("WriteTx after a panic: %v", err)
	}
}

func TestReadPoolIsQueryOnly(t *testing.T) {
	s := openTemp(t)
	if _, err := s.ReadDB().Exec("CREATE TABLE t (id INTEGER)"); err == nil {
		t.Fatal("a write through ReadDB succeeded")
	}
}

func TestPingDoesNotWaitForTheWriter(t *testing.T) {
	s := openTemp(t)
	inTx, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.WriteTx(context.Background(), func(tx *sql.Tx) error {
			close(inTx)
			<-release
			return nil
		})
	}()
	<-inTx
	defer func() {
		close(release)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping during a write transaction: %v", err)
	}
}

func TestReadPoolIsCapped(t *testing.T) {
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if got := s.ReadDB().Stats().MaxOpenConnections; got != 8 {
		t.Errorf("MaxOpenConnections = %d, want 8", got)
	}
}
