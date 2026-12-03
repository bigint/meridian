// Package clickhouse is Meridian's history store: a client for ClickHouse's
// HTTP interface, its schema, and its retention. It uses net/http alone.
//
// Every value reaches ClickHouse as a query parameter ({name:Type} in the SQL,
// param_name in the request), never formatted into SQL text. Table names come
// only from the constants below.
package clickhouse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The tables. The _1m tables are filled by materialized views from the raw
// ones, so only the raw ones are written to.
const (
	TableHostMetrics        = "host_metrics"
	TableContainerMetrics   = "container_metrics"
	TableLogs               = "logs"
	TableBuildLogs          = "build_logs"
	TableHTTP               = "http"
	TableHostMetrics1m      = "host_metrics_1m"
	TableContainerMetrics1m = "container_metrics_1m"
	TableHTTP1m             = "http_1m"
)

// tables is every table, raw first.
var tables = []string{
	TableHostMetrics, TableContainerMetrics, TableLogs, TableBuildLogs, TableHTTP,
	TableHostMetrics1m, TableContainerMetrics1m, TableHTTP1m,
}

// raw is the tables a node's telemetry is written to.
var raw = map[string]bool{
	TableHostMetrics: true, TableContainerMetrics: true, TableLogs: true,
	TableBuildLogs: true, TableHTTP: true,
}

// ErrNotConnected is returned by every call while no connection is set.
var ErrNotConnected = errors.New("clickhouse not connected")

// ErrUnavailable is returned by every call while connected but not ready.
var ErrUnavailable = errors.New("clickhouse unavailable")

// ErrTooLarge is a read whose answer is past maxAnswer.
var ErrTooLarge = errors.New("clickhouse: the answer is too large")

// maxAnswer is the most of a read's answer that is taken into memory.
const maxAnswer = 64 << 20

// errDown marks a failure that says ClickHouse can't be reached.
var errDown = errors.New("clickhouse isn't answering")

const (
	retryEvery = 10 * time.Second // while not ready
	pingEvery  = 30 * time.Second // while ready
)

// readSettings go on every read.
var readSettings = [][2]string{
	{"readonly", "2"},
	{"max_execution_time", "15"},
	{"max_memory_usage", "1073741824"},
	{"max_result_rows", "100000"},
	{"result_overflow_mode", "break"},
	{"output_format_json_quote_64bit_integers", "0"},
}

// Conn is how to reach a ClickHouse: its HTTP interface, a login and a
// database.
type Conn struct{ URL, User, Password, Database string }

// Client talks to the ClickHouse it is connected to, if any. It is safe for
// concurrent use.
type Client struct {
	http *http.Client
	log  *slog.Logger
	kick chan struct{}

	mu   sync.RWMutex
	conn *Conn
	gen  uint64 // changes with the connection

	ready atomic.Bool // connected, answering, and the schema applied
}

// New returns a client with no connection: Use or Connect sets one, and
// Start keeps it ready. It makes no request.
func New(log *slog.Logger) *Client {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Client{log: log, http: &http.Client{
		Timeout: 60 * time.Second,
		// A redirect would carry the login's headers to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, kick: make(chan struct{}, 1)}
}

// Ready is whether ClickHouse has answered a ping and the schema is applied. A
// failed request flips it false, and Start brings it back.
func (c *Client) Ready() bool { return c.ready.Load() }

// Connected is whether a connection is set, ready or not.
func (c *Client) Connected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.conn != nil
}

// Conn is the connection that is set.
func (c *Client) Conn() (Conn, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.conn == nil {
		return Conn{}, false
	}
	return *c.conn, true
}

// Use sets a saved connection without testing it. Start brings it ready.
func (c *Client) Use(conn Conn) {
	c.swap(&conn, false)
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// Disconnect forgets the connection. What it stored stays in ClickHouse.
func (c *Client) Disconnect() {
	c.swap(nil, false)
}

// swap makes conn the connection, ready or not. The ready flag only changes
// under mu, so it never says ready for a connection that isn't the one set.
func (c *Client) swap(conn *Conn, ready bool) {
	c.mu.Lock()
	c.conn = conn
	c.gen++
	c.ready.Store(ready)
	c.mu.Unlock()
}

// markReady says the connection of generation gen is ready, if it is still the
// one set.
func (c *Client) markReady(gen uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen || c.conn == nil {
		return false
	}
	c.ready.Store(true)
	return true
}

// markDown says the connection of generation gen isn't answering, if it is
// still the one set. It reports whether that changed it from ready.
func (c *Client) markDown(gen uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return false
	}
	return c.ready.Swap(false)
}

// Connect tests conn and, if it works, makes it the connection: it pings with
// the login, reads the version, makes the database when it isn't there,
// applies the migrations and the retention, and sets conn, ready. A failure
// leaves the connection as it was. Errors are ClickHouse's first line of
// message, without the password.
func (c *Client) Connect(ctx context.Context, conn Conn, r Retention) (string, error) {
	version, err := c.connect(ctx, conn, r)
	if err != nil {
		return "", errors.New(c.firstLine(err, conn))
	}
	return version, nil
}

func (c *Client) connect(ctx context.Context, conn Conn, r Retention) (string, error) {
	// Before the database is known to exist, requests name none.
	bare := conn
	bare.Database = ""
	var v []struct {
		Version string `json:"version"`
	}
	if err := c.query(ctx, bare, "SELECT version() AS version", nil, &v); err != nil {
		return "", err
	}
	if len(v) == 0 {
		return "", errors.New("clickhouse: no version")
	}
	if err := c.exec(ctx, bare, "CREATE DATABASE IF NOT EXISTS {db:Identifier}", map[string]any{"db": conn.Database}); err != nil {
		// A login that can't create it is fine when it is there.
		var n []struct {
			N uint64 `json:"n"`
		}
		if c.query(ctx, bare, "SELECT count() AS n FROM system.databases WHERE name = {db:String}",
			map[string]any{"db": conn.Database}, &n) != nil || len(n) == 0 || n[0].N == 0 {
			return "", err
		}
	}
	if err := c.migrate(ctx, conn); err != nil {
		return "", err
	}
	if err := c.applyRetention(ctx, conn, r); err != nil {
		return "", err
	}
	c.swap(&conn, true)
	c.log.Info("ClickHouse is ready", "version", v[0].Version, "database", conn.Database)
	return v[0].Version, nil
}

// firstLine is err's first line, with the password taken out.
func (c *Client) firstLine(err error, conn Conn) string {
	msg := err.Error()
	var ue *url.Error
	if errors.As(err, &ue) {
		msg = "can't reach ClickHouse: " + ue.Err.Error()
	}
	msg, _, _ = strings.Cut(msg, "\n")
	if conn.Password != "" {
		msg = strings.ReplaceAll(msg, conn.Password, "***")
	}
	return msg
}

// Start keeps the connection ready until ctx ends: while one is set it pings,
// applies the migrations and then the retention, retrying every 10 s until it
// works, and then pings every 30 s. A connection that went down is migrated
// again when it comes back. retention reads the settings.
func (c *Client) Start(ctx context.Context, retention func(context.Context) (Retention, error)) {
	wait := time.Duration(0)
	var warned uint64     // the connection whose failure was last logged
	var unprepared uint64 // the connection whose failed prepare was last logged
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.kick:
		case <-time.After(wait):
		}
		wait = retryEvery
		c.mu.RLock()
		conn, gen := c.conn, c.gen
		c.mu.RUnlock()
		if conn == nil {
			continue
		}
		if err := c.ping(ctx, *conn); err != nil {
			if ctx.Err() == nil {
				// Say why, once for each connection, and when it goes down.
				if c.markDown(gen) || warned != gen {
					c.log.Warn("ClickHouse isn't answering; history is unavailable", "error", c.firstLine(err, *conn))
				}
				warned = gen
			}
			continue
		}
		if !c.ready.Load() {
			if err := c.prepare(ctx, *conn, retention); err != nil {
				if ctx.Err() == nil && unprepared != gen {
					c.log.Warn("ClickHouse: prepare history", "error", c.firstLine(err, *conn))
					unprepared = gen
				}
				continue
			}
			if !c.markReady(gen) {
				continue // changed meanwhile: go around for the new one
			}
			c.log.Info("ClickHouse is ready", "database", conn.Database)
		}
		wait = pingEvery
	}
}

// note passes err on, marking the connection of generation gen down when err
// says ClickHouse can't be reached.
func (c *Client) note(gen uint64, err error) error {
	if errors.Is(err, errDown) && c.markDown(gen) {
		c.log.Warn("ClickHouse isn't answering; history is unavailable", "error", c.firstLine(err, Conn{}))
		// Don't wait out the ping interval: one lost request on a healthy
		// ClickHouse is back as soon as Start has pinged it.
		select {
		case c.kick <- struct{}{}:
		default:
		}
	}
	return err
}

// active is the connection to use and its generation: ErrNotConnected without
// one, ErrUnavailable while it isn't ready.
func (c *Client) active() (Conn, uint64, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.conn == nil {
		return Conn{}, 0, ErrNotConnected
	}
	if !c.ready.Load() {
		return Conn{}, 0, ErrUnavailable
	}
	return *c.conn, c.gen, nil
}

// prepare applies the migrations and the retention.
func (c *Client) prepare(ctx context.Context, conn Conn, retention func(context.Context) (Retention, error)) error {
	if err := c.migrate(ctx, conn); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if retention == nil {
		return nil
	}
	r, err := retention(ctx)
	if err != nil {
		return fmt.Errorf("read retention: %w", err)
	}
	if err := c.applyRetention(ctx, conn, r); err != nil {
		return fmt.Errorf("apply retention: %w", err)
	}
	return nil
}

func (c *Client) ping(ctx context.Context, conn Conn) error {
	var got []struct {
		One uint8 `json:"one"`
	}
	return c.query(ctx, conn, "SELECT 1 AS one", nil, &got)
}

// Query runs sql, which must be a SELECT, with the read settings and params,
// and decodes its rows into dst, a pointer to a slice of structs with json
// tags.
func (c *Client) Query(ctx context.Context, sql string, params map[string]any, dst any) error {
	conn, gen, err := c.active()
	if err != nil {
		return err
	}
	return c.note(gen, c.query(ctx, conn, sql, params, dst))
}

// Exec runs a statement that returns no rows. It has no read settings.
func (c *Client) Exec(ctx context.Context, sql string, params map[string]any) error {
	conn, gen, err := c.active()
	if err != nil {
		return err
	}
	return c.note(gen, c.exec(ctx, conn, sql, params))
}

// Insert adds rows, newline-delimited JSON objects, to a raw table. The write
// is synchronous: it returns once stored, in the table and the views made from
// it. token makes a retry of the same batch a no-op in both: it must be the
// same for a retry and differ between batches.
func (c *Client) Insert(ctx context.Context, table string, token string, rows io.Reader) error {
	if !raw[table] {
		return fmt.Errorf("clickhouse: %q is not a table to insert into", table)
	}
	conn, gen, err := c.active()
	if err != nil {
		return err
	}
	q := conn.values(nil)
	q.Set("query", "INSERT INTO "+table+" FORMAT JSONEachRow")
	q.Set("async_insert", "0")
	q.Set("deduplicate_blocks_in_dependent_materialized_views", "1")
	q.Set("insert_deduplication_token", token)
	// Rows the schema doesn't know are skipped, so a newer agent doesn't
	// stop an older Meridian's storage.
	q.Set("input_format_skip_unknown_fields", "1")
	body, err := c.do(ctx, conn, q, rows)
	if err != nil {
		return c.note(gen, err)
	}
	return body.Close()
}

func (c *Client) query(ctx context.Context, conn Conn, sql string, params map[string]any, dst any) error {
	q := conn.values(params)
	for _, s := range readSettings {
		q.Set(s[0], s[1])
	}
	body, err := c.do(ctx, conn, q, strings.NewReader(strings.TrimRight(strings.TrimSpace(sql), ";")+"\nFORMAT JSON"))
	if err != nil {
		return err
	}
	defer body.Close()
	var out struct {
		Data json.RawMessage `json:"data"`
	}
	limited := &io.LimitedReader{R: body, N: maxAnswer + 1}
	if err := json.NewDecoder(limited).Decode(&out); err != nil {
		if limited.N <= 0 {
			return ErrTooLarge
		}
		return fmt.Errorf("clickhouse: read the answer: %w", err)
	}
	if err := json.Unmarshal(out.Data, dst); err != nil {
		return fmt.Errorf("clickhouse: decode the rows: %w", err)
	}
	return nil
}

func (c *Client) exec(ctx context.Context, conn Conn, sql string, params map[string]any) error {
	body, err := c.do(ctx, conn, conn.values(params), strings.NewReader(sql))
	if err != nil {
		return err
	}
	return body.Close()
}

// values is the URL query of a request: the database, when one is named, and
// the parameters.
func (conn Conn) values(params map[string]any) url.Values {
	q := url.Values{}
	if conn.Database != "" {
		q.Set("database", conn.Database)
	}
	for name, v := range params {
		q.Set("param_"+name, formatParam(v))
	}
	return q
}

// do posts body to ClickHouse and returns the answer's body. A failure to
// reach it, or a gateway's, wraps errDown.
func (c *Client) do(ctx context.Context, conn Conn, q url.Values, body io.Reader) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(conn.URL, "/")+"/?"+q.Encode(), body)
	if err != nil {
		return nil, fmt.Errorf("clickhouse: %w", err)
	}
	if conn.User != "" {
		req.Header.Set("X-ClickHouse-User", conn.User)
	}
	if conn.Password != "" {
		req.Header.Set("X-ClickHouse-Key", conn.Password)
	}
	if req.GetBody != nil {
		// Go resends a POST whose kept-alive connection the server had
		// already closed only when it is marked idempotent, and every request
		// here is, or is harmless twice: reads, IF NOT EXISTS, MODIFY and
		// TRUNCATE statements, and inserts by their deduplication token. The empty value marks it without sending
		// the header.
		req.Header["Idempotency-Key"] = []string{}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("clickhouse: %w", ctx.Err())
		}
		return nil, fmt.Errorf("%w: %w", errDown, err)
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return nil, fmt.Errorf("%w: status %d", errDown, resp.StatusCode)
		}
		return nil, fmt.Errorf("clickhouse: status %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	return resp.Body, nil
}

// formatParam is v as ClickHouse reads a query parameter of its type.
func formatParam(v any) string {
	switch v := v.(type) {
	case string:
		return escapeText(v)
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.FormatInt(int64(v), 10)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	case time.Time:
		return v.UTC().Format("2006-01-02 15:04:05.000000000")
	case []string:
		parts := make([]string, len(v))
		for i, s := range v {
			// An array is read as a literal: quoted elements, \ and ' escaped.
			parts[i] = "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
		}
		return "[" + strings.Join(parts, ",") + "]"
	case []int64:
		parts := make([]string, len(v))
		for i, n := range v {
			parts[i] = strconv.FormatInt(n, 10)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case []uint64:
		parts := make([]string, len(v))
		for i, n := range v {
			parts[i] = strconv.FormatUint(n, 10)
		}
		return "[" + strings.Join(parts, ",") + "]"
	default:
		return fmt.Sprint(v)
	}
}

// escapeText is s as ClickHouse reads a query parameter: escaped text, where
// a backslash starts an escape.
func escapeText(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`).Replace(s)
}
