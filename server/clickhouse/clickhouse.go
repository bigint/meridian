// Package clickhouse keeps history in ClickHouse, spoken to over its HTTP interface: a query is
// the request's body, its settings and parameters are in the URL, and rows come back as
// JSONEachRow. Every value goes as a query parameter, never as SQL text.
package clickhouse

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/store"
)

const (
	TableHostMetrics        = "host_metrics"
	TableContainerMetrics   = "container_metrics"
	TableLogs               = "logs"
	TableHTTP               = "http"
	TableHostMetrics1m      = "host_metrics_1m"
	TableContainerMetrics1m = "container_metrics_1m"
	TableHTTP1m             = "http_1m"
	TableHTTPSplit1m        = "http_split_1m"
)

var tables = [8]string{
	TableHostMetrics,
	TableContainerMetrics,
	TableLogs,
	TableHTTP,
	TableHostMetrics1m,
	TableContainerMetrics1m,
	TableHTTP1m,
	TableHTTPSplit1m,
}

// Past a limit is refused, not cut, so a chart never shows a part as the whole.
var readSettings = [6][2]string{
	{"readonly", "2"},
	{"max_execution_time", "15"},
	{"max_memory_usage", "1073741824"},
	{"max_result_rows", "100000"},
	{"max_result_bytes", "67108864"},
	{"result_overflow_mode", "throw"},
}

const timeout = time.Minute

// Params are query parameters, read in the SQL as `{name:Type}`. Values are strings, integers or
// string slices.
type Params map[string]any

// ErrUnavailable: ClickHouse isn't ready, so nothing was sent.
var ErrUnavailable = errors.New("clickhouse unavailable")

// ErrTimeout is one slow query: it says nothing of whether ClickHouse is up.
var ErrTimeout = errors.New("clickhouse: no answer in time")

// unreachableError: ClickHouse didn't answer, or a proxy in front of it answered instead.
type unreachableError struct {
	cause error
}

func (e *unreachableError) Error() string {
	return "can't reach ClickHouse: " + e.cause.Error()
}

func (e *unreachableError) Unwrap() error {
	return e.cause
}

// exception is ClickHouse's own refusal of a query, in its words.
type exception struct {
	message string
}

func (e *exception) Error() string {
	return "clickhouse: " + e.message
}

// IsDown says whether err is ClickHouse not answering at all.
func IsDown(err error) bool {
	var down *unreachableError
	return errors.As(err, &down)
}

// IsRefused says whether ClickHouse refused the rows themselves, so sending them again can't help.
func IsRefused(err error) bool {
	return says(err, "CANNOT_PARSE", "INCORRECT_DATA", "TYPE_MISMATCH", "OUT_OF_RANGE")
}

// LimitOf is the read limit err hit, if it hit one.
func LimitOf(err error) (Limit, bool) {
	switch {
	case says(err, "TIMEOUT_EXCEEDED"):
		return LimitTime, true
	case says(err, "MEMORY_LIMIT_EXCEEDED"):
		return LimitMemory, true
	case says(err, "TOO_MANY_ROWS", "TOO_MANY_BYTES", "QUERY_IS_TOO_LARGE", "TOO_DEEP", "TOO_BIG_AST", "TOO_LARGE"):
		return LimitSize, true
	}
	return 0, false
}

// says is whether err is an exception naming one of codes, such as `(TIMEOUT_EXCEEDED)`.
func says(err error, codes ...string) bool {
	var refused *exception
	if !errors.As(err, &refused) {
		return false
	}
	for _, code := range codes {
		if strings.Contains(refused.message, code) {
			return true
		}
	}
	return false
}

// badResponse is an answer that wasn't a success.
func badResponse(message string) error {
	if strings.Contains(message, "DB::Exception") {
		return &exception{message: message}
	}
	// Without ClickHouse's own exception, the answer came from a proxy in front of it.
	return &unreachableError{cause: errors.New("bad response: " + message)}
}

// Limit is a read limit a query ran into.
type Limit int

const (
	LimitTime Limit = iota
	LimitMemory
	LimitSize
)

// String says which limit, as a sentence for the user.
func (l Limit) String() string {
	switch l {
	case LimitTime:
		return "The read ran past 15 seconds."
	case LimitMemory:
		return "The read needed more than 1 GiB of memory."
	default:
		return "The read is too large."
	}
}

// Retention is how many days history keeps events (logs, requests) and metrics.
type Retention struct {
	EventDays   int64
	MetricsDays int64
}

// Client is shared: its users share the connection and its readiness.
type Client struct {
	config config.ClickHouse
	http   *http.Client
	// mu guards ready and saidDown.
	mu       sync.Mutex
	ready    bool
	saidDown bool
	// kick wakes the keeper to check on ClickHouse now.
	kick chan struct{}
	// Held while applying, so an older read of the saved retention never lands after a newer one.
	retentionMu sync.Mutex
}

// NewClient: Meridian sends times without a zone, so they are read and written as UTC.
func NewClient(conn config.ClickHouse) *Client {
	// Straight to ClickHouse, never through a proxy the environment names.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Client{
		config: conn,
		http:   &http.Client{Transport: transport},
		kick:   make(chan struct{}, 1),
	}
}

func (c *Client) Ready() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ready
}

// Query reads rows into out, a pointer to a slice of structs with json tags.
func (c *Client) Query(ctx context.Context, sql string, params Params, out any) error {
	if err := c.active(); err != nil {
		return err
	}
	return c.note(c.read(ctx, false, sql, params, out))
}

func (c *Client) Exec(ctx context.Context, sql string, params Params) error {
	if err := c.active(); err != nil {
		return err
	}
	return c.note(c.run(ctx, false, sql, params))
}

// Insert puts rows into a raw table; token makes a retry of the same batch a no-op.
func (c *Client) Insert(ctx context.Context, table proto.Table, token string, rows []byte) error {
	if err := c.active(); err != nil {
		return err
	}
	query := url.Values{}
	query.Set("query", "INSERT INTO "+table.String()+" FORMAT JSONEachRow")
	query.Set("async_insert", "0")
	query.Set("deduplicate_blocks_in_dependent_materialized_views", "1")
	query.Set("insert_deduplication_token", token)
	_, err := c.request(ctx, false, query, rows)
	return c.note(err)
}

func (c *Client) active() error {
	if c.Ready() {
		return nil
	}
	return ErrUnavailable
}

// note marks ClickHouse down when err says it is, and wakes the keeper.
func (c *Client) note(err error) error {
	if err == nil {
		return nil
	}
	if IsDown(err) && c.sayDown() {
		slog.Warn("ClickHouse isn't answering; history is unavailable", "error", err.Error())
		select {
		case c.kick <- struct{}{}:
		default:
		}
	}
	return err
}

func (c *Client) markReady() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ready = true
	c.saidDown = false
}

// sayDown is true only for the first caller per outage, who logs it.
func (c *Client) sayDown() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ready = false
	said := c.saidDown
	c.saidDown = true
	return !said
}

// read runs a query and decodes its rows into out; bare names no database.
func (c *Client) read(ctx context.Context, bare bool, sql string, params Params, out any) error {
	query := values(params)
	for _, setting := range readSettings {
		query.Set(setting[0], setting[1])
	}
	query.Set("default_format", "JSONEachRow")
	query.Set("output_format_json_quote_64bit_integers", "0")
	body, err := c.request(ctx, bare, query, []byte(sql))
	if err != nil {
		return err
	}
	return decode(body, out)
}

// run runs a statement and drops any answer; bare names no database.
func (c *Client) run(ctx context.Context, bare bool, sql string, params Params) error {
	_, err := c.request(ctx, bare, values(params), []byte(sql))
	return err
}

// request posts body with query's settings, within timeout, and returns the answer.
func (c *Client) request(ctx context.Context, bare bool, query url.Values, body []byte) ([]byte, error) {
	base, err := url.Parse(c.config.URL)
	if err != nil {
		return nil, fmt.Errorf("clickhouse: invalid params: %w", err)
	}
	query.Set("session_timezone", "UTC")
	if !bare {
		query.Set("database", c.config.Database)
	}
	base.RawQuery = query.Encode()

	timed, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(timed, http.MethodPost, base.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("clickhouse: invalid params: %w", err)
	}
	if c.config.User != "" {
		req.Header.Set("X-ClickHouse-User", c.config.User)
	}
	if c.config.Password != "" {
		req.Header.Set("X-ClickHouse-Key", c.config.Password)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, sendError(ctx, timed, err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, sendError(ctx, timed, err)
	}
	code := resp.Header.Get("X-ClickHouse-Exception-Code")
	if resp.StatusCode != http.StatusOK || code != "" {
		return nil, badResponse(reason(resp.StatusCode, code, answer))
	}
	// An exception after the rows began comes at the end of the answer.
	if message, ok := lateException(answer, resp.Header.Get("X-ClickHouse-Exception-Tag")); ok {
		return nil, badResponse(message)
	}
	return answer, nil
}

// sendError tells a query that ran out of time from one that never got an answer.
func sendError(ctx, timed context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("clickhouse: %w", ctx.Err())
	}
	if errors.Is(timed.Err(), context.DeadlineExceeded) {
		return ErrTimeout
	}
	// Its URL carries the query's parameters, which don't belong in a log line.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return &unreachableError{cause: fmt.Errorf("network error: %w", err)}
}

// reason is a failed answer's own text, else its code or status.
func reason(status int, code string, body []byte) string {
	text := strings.TrimSpace(string(body))
	if text != "" {
		return text
	}
	if code != "" {
		return "Code: " + code
	}
	reason := http.StatusText(status)
	if reason == "" {
		reason = "<unknown>"
	}
	return strconv.Itoa(status) + " " + reason
}

// lateException finds an exception ClickHouse wrote after rows it had already sent:
// framed by the response's exception tag (25.11 and later), or as a last line naming its code.
func lateException(body []byte, tag string) (string, bool) {
	const marker = "\r\n__exception__\r\n"
	if tag != "" && bytes.HasSuffix(body, []byte(marker)) {
		rest := bytes.TrimSuffix(body, []byte(marker))
		rest, ok := bytes.CutSuffix(rest, []byte(tag))
		if !ok {
			return "", false
		}
		rest, ok = bytes.CutSuffix(rest, []byte(" "))
		if !ok {
			return "", false
		}
		start := bytes.LastIndexByte(rest, '\n') + 1
		length, err := strconv.Atoi(string(rest[start:]))
		if err != nil || length > start {
			return "found an exception tag in the response but not its message", true
		}
		return strings.TrimSpace(string(rest[start-length : start])), true
	}
	if !bytes.HasSuffix(body, []byte("))\n")) {
		return "", false
	}
	at := bytes.LastIndex(body, []byte("Code:"))
	if at < 0 {
		return "", false
	}
	text := body[at:]
	if !bytes.Contains(text, []byte("DB::")) || !bytes.Contains(text, []byte("Exception:")) {
		return "", false
	}
	return string(text[:len(text)-1]), true
}

// decode reads JSONEachRow lines into out, a pointer to a slice.
func decode(body []byte, out any) error {
	var all bytes.Buffer
	all.WriteByte('[')
	first := true
	for line := range bytes.SplitSeq(body, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		// An exception after the rows began, written as a row of its own.
		if bytes.HasPrefix(line, []byte(`{"exception":`)) {
			var failed struct {
				Exception string `json:"exception"`
			}
			if json.Unmarshal(line, &failed) == nil {
				return badResponse(failed.Exception)
			}
		}
		if !first {
			all.WriteByte(',')
		}
		first = false
		all.Write(line)
	}
	all.WriteByte(']')
	if err := json.Unmarshal(all.Bytes(), out); err != nil {
		return fmt.Errorf("clickhouse: data format error: %w", err)
	}
	return nil
}

// values puts each parameter in the URL as ClickHouse reads it: text unquoted with its specials
// escaped, a list in brackets with its strings quoted.
func values(params Params) url.Values {
	query := url.Values{}
	for name, value := range params {
		query.Set("param_"+name, param(value))
	}
	return query
}

func param(value any) string {
	switch v := value.(type) {
	case string:
		return escape(v)
	case []string:
		items := make([]string, len(v))
		for i, item := range v {
			items[i] = "'" + escape(item) + "'"
		}
		return "[" + strings.Join(items, ",") + "]"
	default:
		return fmt.Sprint(v)
	}
}

func escape(text string) string {
	var out strings.Builder
	for _, r := range text {
		switch r {
		case '\\', '\'', '`', '\t', '\n':
			out.WriteByte('\\')
		}
		out.WriteRune(r)
	}
	return out.String()
}

// firstLine is err's first line with the password hidden, for a log line.
func firstLine(err error, password string) string {
	line, _, _ := strings.Cut(err.Error(), "\n")
	return scrub(line, password)
}

func scrub(text string, password string) string {
	if password == "" {
		return text
	}
	return strings.ReplaceAll(text, password, "***")
}

// SavedRetention is the retention saved in Postgres.
func SavedRetention(ctx context.Context, st *store.Store) (Retention, error) {
	var retention Retention
	err := st.Read().QueryRow(ctx, "SELECT event_days, metrics_days FROM retention WHERE id = 1").
		Scan(&retention.EventDays, &retention.MetricsDays)
	if err != nil {
		return Retention{}, err
	}
	return retention, nil
}

// SaveRetention saves retention in Postgres; ApplySavedRetention then applies it.
func SaveRetention(ctx context.Context, tx store.DB, retention Retention, now time.Time) error {
	_, err := tx.Exec(ctx,
		"UPDATE retention SET event_days = $1, metrics_days = $2, updated_at = $3 WHERE id = 1",
		retention.EventDays, retention.MetricsDays, now)
	return err
}
