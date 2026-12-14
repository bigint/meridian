// Package store is Meridian's Postgres: its pools, its write lock and its migrations.
//
// Every write goes through [Store.Write] or [Store.WriteIn]. A global writer holds the advisory
// lock alone, so global writers run one at a time and exclude every scoped one. A scoped writer shares
// it and locks only its scope, so writers of different servers or builds run side by side.
// Presence's checkpoint and [Store.ForgetChanges] share it too ([Store.Shared]), with no scope: neither
// writes a row another writer does.
package store

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Snapshot runners check on readers before they write.
const readers = 16

// Scoped writers run side by side; global ones still queue on the lock.
const writers = 16

// A burst of snapshots can hold every writer for a while; the lock wait is bounded by writerLimits.
const writerAcquireTimeout = time.Minute

// "meridian" in ASCII.
const writeLock int64 = 0x6d65_7269_6469_616e

// Scope locks use the two-int4 key space, which never meets writeLock's.
const (
	serverLocks int32 = 1
	buildLocks  int32 = 2
)

// So a stalled writer can't hold the write lock, and every other writer, for good.
var writerLimits = [][2]string{
	{"lock_timeout", "30s"},
	{"idle_in_transaction_session_timeout", "60s"},
}

var readerLimits = [][2]string{
	{"default_transaction_read_only", "on"},
	{"statement_timeout", "30s"},
}

// How long the pools keep a connection, and an idle one.
const (
	connLifetime = 30 * time.Minute
	connIdleTime = 10 * time.Minute
)

// LockNotAvailable is Postgres's lock_not_available.
const LockNotAvailable = "55P03"

// Tx is a write transaction: roll it back or commit it.
type Tx = pgx.Tx

// DB is what a query runs on: a pool, a transaction or a connection.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Scope is what a scoped writer may change: only rows of that server, or of that build.
type Scope struct {
	class int32
	id    uuid.UUID
}

// ScopeServer is the rows of one server.
func ScopeServer(id uuid.UUID) Scope {
	return Scope{class: serverLocks, id: id}
}

// ScopeBuild is the rows of one build.
func ScopeBuild(id uuid.UUID) Scope {
	return Scope{class: buildLocks, id: id}
}

// Two ids folding to one key only wait on each other.
func (s Scope) key() (int32, int32) {
	high := uint64(0)
	low := uint64(0)
	for i := range 8 {
		high = high<<8 | uint64(s.id[i])
		low = low<<8 | uint64(s.id[8+i])
	}
	folded := high ^ low
	key := uint32(folded) ^ uint32(folded>>32)
	return s.class, int32(key)
}

// ErrURL, ErrOpen and ErrMigrate say which step of Open failed; check them with errors.Is.
var (
	ErrURL     = errors.New("MERIDIAN_DATABASE_URL isn't a Postgres URL")
	ErrOpen    = errors.New("connect to Postgres")
	ErrMigrate = errors.New("migrate the database")
)

// For the lead's connection only: a held turn waits on Cloudflare, idle far longer.
var leadSettings = []string{
	// Ended once idle this long: a holder that stopped checking has hung.
	"SET idle_session_timeout = '30s'",
	// A holder whose host went away without a word is found within about 25 s.
	"SET tcp_keepalives_idle = 10",
	"SET tcp_keepalives_interval = 5",
	"SET tcp_keepalives_count = 3",
}

// Held is an advisory lock on its own connection, outside the pool.
type Held struct {
	conn *pgx.Conn
}

// Check fails once the connection, and so the lock, is gone.
func (h *Held) Check(ctx context.Context) error {
	_, err := h.conn.Exec(ctx, "SELECT 1")
	return err
}

// Release lets go of the lock by closing its connection.
func (h *Held) Release(ctx context.Context) {
	_ = h.conn.Close(ctx)
}

// Store holds the read and write pools.
type Store struct {
	read  *pgxpool.Pool
	write *pgxpool.Pool
}

// About is the Postgres server's version and the database's size.
type About struct {
	Version string
	Bytes   int64
}

// Open connects the write pool, runs the migrations in migrations (the files of
// server/migrations), then makes the read pool, which connects when first used.
func Open(ctx context.Context, url string, migrations fs.FS) (*Store, error) {
	base, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrURL, err)
	}
	// Every session reads dates in ISO form and UTC, text in UTF-8, and floats in full.
	base.ConnConfig.RuntimeParams["DateStyle"] = "ISO, MDY"
	base.ConnConfig.RuntimeParams["client_encoding"] = "UTF8"
	base.ConnConfig.RuntimeParams["TimeZone"] = "UTC"
	base.ConnConfig.RuntimeParams["extra_float_digits"] = "2"
	base.ConnConfig.RuntimeParams["application_name"] = "meridian"
	base.MaxConnLifetime = connLifetime
	base.MaxConnIdleTime = connIdleTime
	base.AfterConnect = useTypes

	writeConfig := base.Copy()
	writeConfig.MaxConns = writers
	addOptions(writeConfig, writerLimits)
	write, err := pgxpool.NewWithConfig(ctx, writeConfig)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOpen, err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, writerAcquireTimeout)
	err = write.Ping(pingCtx)
	cancel()
	if err != nil {
		write.Close()
		return nil, fmt.Errorf("%w: %w", ErrOpen, err)
	}
	if err := migrate(ctx, write, migrations); err != nil {
		write.Close()
		return nil, fmt.Errorf("%w: %w", ErrMigrate, err)
	}

	readConfig := base.Copy()
	readConfig.MaxConns = readers
	addOptions(readConfig, readerLimits)
	read, err := pgxpool.NewWithConfig(ctx, readConfig)
	if err != nil {
		write.Close()
		return nil, fmt.Errorf("%w: %w", ErrOpen, err)
	}
	return &Store{read: read, write: write}, nil
}

// Each setting goes in the startup "options" as "-c name=value", after any the URL has.
func addOptions(config *pgxpool.Config, settings [][2]string) {
	options := config.ConnConfig.RuntimeParams["options"]
	for _, setting := range settings {
		if options != "" {
			options += " "
		}
		options += "-c " + setting[0] + "=" + setting[1]
	}
	config.ConnConfig.RuntimeParams["options"] = options
}

// JSON and JSONB columns read and write with encoding/json/v2, and times read in UTC.
func useTypes(_ context.Context, conn *pgx.Conn) error {
	types := conn.TypeMap()
	timeType := &pgtype.Type{
		Name:  "timestamptz",
		OID:   pgtype.TimestamptzOID,
		Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
	}
	types.RegisterType(timeType)
	types.RegisterType(&pgtype.Type{
		Name:  "_timestamptz",
		OID:   pgtype.TimestamptzArrayOID,
		Codec: &pgtype.ArrayCodec{ElementType: timeType},
	})
	jsonType := &pgtype.Type{
		Name:  "json",
		OID:   pgtype.JSONOID,
		Codec: &pgtype.JSONCodec{Marshal: marshalJSON, Unmarshal: unmarshalJSON},
	}
	jsonbType := &pgtype.Type{
		Name:  "jsonb",
		OID:   pgtype.JSONBOID,
		Codec: &pgtype.JSONBCodec{Marshal: marshalJSON, Unmarshal: unmarshalJSON},
	}
	types.RegisterType(jsonType)
	types.RegisterType(jsonbType)
	types.RegisterType(&pgtype.Type{
		Name:  "_json",
		OID:   pgtype.JSONArrayOID,
		Codec: &pgtype.ArrayCodec{ElementType: jsonType},
	})
	types.RegisterType(&pgtype.Type{
		Name:  "_jsonb",
		OID:   pgtype.JSONBArrayOID,
		Codec: &pgtype.ArrayCodec{ElementType: jsonbType},
	})
	return nil
}

func marshalJSON(v any) ([]byte, error) {
	return json.Marshal(v)
}

func unmarshalJSON(data []byte, v any) error {
	return json.Unmarshal(data, v)
}

// Read is the read-only pool: writes go through [Store.Write].
func (s *Store) Read() *pgxpool.Pool {
	return s.read
}

// A connection of the write pool, taken out of it for good.
func (s *Store) detached(ctx context.Context) (*pgx.Conn, error) {
	acquireCtx, cancel := context.WithTimeout(ctx, writerAcquireTimeout)
	defer cancel()
	conn, err := s.write.Acquire(acquireCtx)
	if err != nil {
		return nil, err
	}
	return conn.Hijack(), nil
}

// Hold is held by one replica at a time until [Held.Release]; a replica that dies lets go with its
// connection.
func (s *Store) Hold(ctx context.Context, key int64) (*Held, error) {
	conn, err := s.detached(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", key); err != nil {
		_ = conn.Close(context.Background())
		return nil, err
	}
	return &Held{conn: conn}, nil
}

// TryLead is like [Store.Hold], but returns nil at once if another replica holds it. Postgres lets
// go of it soon after the holder stops checking it every few seconds, as [Held.Check] does, or its
// host goes silent; otherwise a dead or hung holder would keep it for hours.
func (s *Store) TryLead(ctx context.Context, key int64) (*Held, error) {
	conn, err := s.detached(ctx)
	if err != nil {
		return nil, err
	}
	for _, setting := range leadSettings {
		if _, err := conn.Exec(ctx, setting); err != nil {
			_ = conn.Close(context.Background())
			return nil, err
		}
	}
	var held bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&held); err != nil {
		_ = conn.Close(context.Background())
		return nil, err
	}
	if !held {
		_ = conn.Close(context.Background())
		return nil, nil
	}
	return &Held{conn: conn}, nil
}

// Notify is a hint to every replica; needs no lock, and the read pool is read only.
func (s *Store) Notify(ctx context.Context, channel string, payload string) error {
	_, err := s.write.Exec(ctx, "SELECT pg_notify($1, $2)", channel, payload)
	return err
}

// Notes is for the replicas' own notes (who is here, which agent lines each holds): no lock, since
// nothing in the change feed reads them.
func (s *Store) Notes() *pgxpool.Pool {
	return s.write
}

func (s *Store) begin(ctx context.Context) (Tx, error) {
	acquireCtx, cancel := context.WithTimeout(ctx, writerAcquireTimeout)
	defer cancel()
	return s.write.Begin(acquireCtx)
}

// Write begins a transaction that holds the write lock alone.
func (s *Store) Write(ctx context.Context) (Tx, error) {
	tx, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", writeLock); err != nil {
		_ = tx.Rollback(context.Background())
		return nil, err
	}
	return tx, nil
}

// Shared writes beside other shared writers, but never beside [Store.Write].
func (s *Store) Shared(ctx context.Context) (Tx, error) {
	tx, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared($1)", writeLock); err != nil {
		_ = tx.Rollback(context.Background())
		return nil, err
	}
	return tx, nil
}

// WriteIn takes always the global lock first, then the scope's, so two writers never wait on each
// other in a ring.
func (s *Store) WriteIn(ctx context.Context, scope Scope) (Tx, error) {
	tx, err := s.Shared(ctx)
	if err != nil {
		return nil, err
	}
	class, key := scope.key()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, $2)", class, key); err != nil {
		_ = tx.Rollback(context.Background())
		return nil, err
	}
	return tx, nil
}

// ForgetChanges deletes changes every feed has had time to take: older than before, from finished
// transactions only, so a change an older transaction still holds back stays until it can be taken.
func (s *Store) ForgetChanges(ctx context.Context, before time.Time) error {
	tx, err := s.Shared(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(ctx,
		`DELETE FROM changes
             WHERE at < $1 AND xid < pg_snapshot_xmin(pg_current_snapshot())`,
		before)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Ping checks Postgres answers.
func (s *Store) Ping(ctx context.Context) error {
	_, err := s.read.Exec(ctx, "SELECT 1")
	return err
}

// About reads Postgres's version and the database's size.
func (s *Store) About(ctx context.Context) (About, error) {
	var version string
	var bytes int64
	err := s.read.QueryRow(ctx,
		"SELECT current_setting('server_version'), pg_database_size(current_database())",
	).Scan(&version, &bytes)
	if err != nil {
		return About{}, err
	}
	// Packagers add their own build after a space: "18.1 (Debian …)".
	fields := strings.Fields(version)
	version = ""
	if len(fields) > 0 {
		version = fields[0]
	}
	return About{Version: version, Bytes: bytes}, nil
}

// Close closes both pools, waiting for their connections to come back.
func (s *Store) Close() {
	s.read.Close()
	s.write.Close()
}

// Now is the time in UTC, to the second.
func Now() time.Time {
	return time.Now().UTC().Truncate(time.Second)
}
