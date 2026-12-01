// Package store opens Meridian's SQLite database: one serialized writer and a
// pool of readers, in WAL mode.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// Store holds one write connection and a read pool over the same file.
type Store struct {
	write *sql.DB
	read  *sql.DB
}

// readConns is the size of the read pool.
const readConns = 8

// Open opens (creating if needed) the database at path.
func Open(ctx context.Context, path string) (*Store, error) {
	write, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		return nil, fmt.Errorf("open write db: %w", err)
	}
	write.SetMaxOpenConns(1)
	if err := write.PingContext(ctx); err != nil {
		write.Close()
		return nil, fmt.Errorf("open write db: %w", err)
	}
	// Switch to WAL before readers connect; the setting persists in the file.
	var mode string
	if err := write.QueryRowContext(ctx, "PRAGMA journal_mode = WAL").Scan(&mode); err != nil {
		write.Close()
		return nil, fmt.Errorf("enable WAL: %w", err)
	}

	read, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		write.Close()
		return nil, fmt.Errorf("open read db: %w", err)
	}
	// Capped so a burst of requests cannot exhaust file descriptors or memory.
	read.SetMaxOpenConns(readConns)
	read.SetMaxIdleConns(readConns)
	if err := read.PingContext(ctx); err != nil {
		write.Close()
		read.Close()
		return nil, fmt.Errorf("open read db: %w", err)
	}
	return &Store{write: write, read: read}, nil
}

func dsn(path string, writer bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")
	if writer {
		q.Set("_txlock", "immediate")
	} else {
		q.Add("_pragma", "query_only(1)")
	}
	return (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: q.Encode()}).String()
}

// Close closes both pools.
func (s *Store) Close() error {
	return errors.Join(s.write.Close(), s.read.Close())
}

// Ping checks that the database can be reached. It uses the read pool, so it
// never waits behind a write transaction.
func (s *Store) Ping(ctx context.Context) error {
	return s.read.PingContext(ctx)
}

// ReadDB is the pool for queries. The pool is capped at readConns
// connections, and open rows hold their connection until they are closed: a
// reader must not hold rows open while it makes another read, or enough
// requests doing so at once wait on each other for ever. Read the rows into
// memory and close them first.
func (s *Store) ReadDB() *sql.DB { return s.read }

// WriteTx runs fn in a BEGIN IMMEDIATE transaction on the single write
// connection, committing if fn returns nil and rolling back otherwise.
func (s *Store) WriteTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin write tx: %w", err)
	}
	// Frees the only write connection if fn panics. After a commit or the
	// rollback below it does nothing.
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return errors.Join(err, fmt.Errorf("rollback: %w", rbErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit write tx: %w", err)
	}
	return nil
}
