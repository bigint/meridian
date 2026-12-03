package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The tables the agent ships to, as Meridian's /agent/telemetry names them.
const (
	tableHostMetrics      = "host_metrics"
	tableContainerMetrics = "container_metrics"
	tableLogs             = "logs"
	tableHTTP             = "http"
)

const (
	telemetryPath    = "/agent/telemetry"
	telemetryTimeout = 30 * time.Second

	shipEvery    = 2 * time.Second // a batch goes at most this long after its first row
	maxShipBytes = 1 << 20         // of NDJSON before gzip, per batch
	maxShipRows  = 10000

	// Metrics rows (host_metrics and container_metrics together) are kept in
	// a ring this big while Meridian is unreachable; past it the oldest go,
	// and are counted.
	maxMetricsBuffer = 16 << 20
	// Log and HTTP sources wait (never drop) while this much is pending.
	maxEventsPending = 4 << 20

	shipBackoffMin = time.Second
	shipBackoffMax = time.Minute
)

var shipTables = []string{tableHostMetrics, tableContainerMetrics, tableLogs, tableHTTP}

// ids are the Meridian IDs a container carries in its labels: Kaji sets
// meridian.project, meridian.service and meridian.deployment. Containers
// started before those labels carry only service=svc-<id>; their project and
// deployment are 0 and Meridian fills in the project.
type ids struct {
	Project    int64 `json:"project"`
	Service    int64 `json:"service"`
	Deployment int64 `json:"deployment"`
}

// labelIDs reads a container's ids from its labels.
func labelIDs(labels map[string]string) ids {
	id := func(key string) int64 {
		n, err := strconv.ParseInt(strings.TrimSpace(labels[key]), 10, 64)
		if err != nil || n < 0 {
			return 0
		}
		return n
	}
	out := ids{Project: id("meridian.project"), Service: id("meridian.service"), Deployment: id("meridian.deployment")}
	if out.Service == 0 {
		if raw, ok := strings.CutPrefix(labels["service"], "svc-"); ok {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
				out.Service = n
			}
		}
	}
	return out
}

// The rows of each table, as they go on the wire: one JSON object a line, ts
// in RFC 3339 with nanoseconds.

type hostRow struct {
	TS        time.Time `json:"ts"`
	CPUCores  float64   `json:"cpu_cores"`
	Cores     uint32    `json:"cores"`
	MemUsed   uint64    `json:"mem_used"`
	MemTotal  uint64    `json:"mem_total"`
	Load1     float64   `json:"load1"`
	DiskUsed  uint64    `json:"disk_used,omitempty"` // omitted when unknown: the store keeps 0
	DiskTotal uint64    `json:"disk_total,omitempty"`
	NetRx     uint64    `json:"net_rx"` // bytes a second over the window
	NetTx     uint64    `json:"net_tx"`
}

type containerRow struct {
	TS        time.Time `json:"ts"`
	Container string    `json:"container"` // the full id
	ids
	CPUCores  float64 `json:"cpu_cores"`
	CPULimit  float64 `json:"cpu_limit"` // 0 when unlimited
	MemUsed   uint64  `json:"mem_used"`
	MemLimit  uint64  `json:"mem_limit"`
	NetRx     uint64  `json:"net_rx"` // bytes a second over the window
	NetTx     uint64  `json:"net_tx"`
	DiskRead  uint64  `json:"disk_read"`
	DiskWrite uint64  `json:"disk_write"`
}

type logRow struct {
	TS        time.Time `json:"ts"`
	Container string    `json:"container"`
	ids
	Stream  string `json:"stream"` // stdout or stderr
	Message string `json:"message"`
}

// position: once its batch is accepted, a log row moves its container's
// saved position to its timestamp.
func (r logRow) position() (string, time.Time) { return r.Container, r.TS }

type httpRow struct {
	TS        time.Time `json:"ts"`
	Container string    `json:"container"` // the container that served the request
	ids
	Method     string `json:"method"`
	Host       string `json:"host"`
	Path       string `json:"path"`
	Query      string `json:"query"`
	Status     uint16 `json:"status"`
	DurationUS uint64 `json:"duration_us"`
	RxBytes    uint64 `json:"rx_bytes"`
	TxBytes    uint64 `json:"tx_bytes"`
	ClientIP   string `json:"client_ip"`
	Country    string `json:"country"`
	UserAgent  string `json:"user_agent"`
	Proto      string `json:"proto"`
	CFRay      string `json:"cf_ray"`
	// Source is the followed container the line was read from (Torii), whose
	// saved position the row moves once its batch is accepted. Not shipped.
	Source string `json:"-"`
}

// position: an HTTP row moves the saved position of the Torii container it
// was read from.
func (r httpRow) position() (string, time.Time) { return r.Source, r.TS }

// positioned rows move a followed container's saved position once Meridian
// accepts their batch.
type positioned interface {
	position() (container string, ts time.Time)
}

// sourceHealth is one table's entry in the snapshot's "collect".
type sourceHealth struct {
	LastBatchAt   *time.Time `json:"last_batch_at"`
	RowsDropped1h int64      `json:"rows_dropped_1h"`
	LastError     string     `json:"last_error,omitempty"`
}

// queuedRow is one encoded row waiting to ship.
type queuedRow struct {
	line []byte // JSON and a newline
	pos  string // the followed container it advances, or ""
	ts   time.Time
}

// shipQueue is one table's pending rows and health.
type shipQueue struct {
	table    string
	ring     bool // metrics: drop the oldest past maxMetricsBuffer
	rows     []queuedRow
	bytes    int
	first    time.Time     // when the oldest pending row arrived
	kick     chan struct{} // a row arrived
	retrying bool          // the batch in flight is being retried

	lastBatchAt *time.Time
	lastErr     string
	drops       [60]dropBucket // per minute, for rows_dropped_1h
}

type dropBucket struct {
	minute int64
	n      int64
}

func (q *shipQueue) countDrops(now time.Time, n int64) {
	if n <= 0 {
		return
	}
	m := now.Unix() / 60
	b := &q.drops[m%int64(len(q.drops))]
	if b.minute != m {
		*b = dropBucket{minute: m}
	}
	b.n += n
}

func (q *shipQueue) dropped1h(now time.Time) int64 {
	m := now.Unix() / 60
	var n int64
	for _, b := range q.drops {
		if m-b.minute < int64(len(q.drops)) {
			n += b.n
		}
	}
	return n
}

// shipper sends collected rows to Meridian's /agent/telemetry: per table,
// gzipped NDJSON batches of at most maxShipRows rows and maxShipBytes, sent
// shipEvery after their first row (or sooner once full), one in flight per
// table. A 429, a 5xx or a network failure retries the same batch, with the
// same batch ID, after Retry-After (a 503 with Retry-After: 15 while the node
// is not registered yet, too) or a backoff of 1 s doubling to a minute;
// while a log or HTTP batch retries its sources wait in add. A 401, 403 or
// 404 retries too: it is a setup problem, not bad rows. Any other 4xx drops
// the batch and counts its rows. A 409 (history is off) drops it and calls
// onHistoryOff.
//
// Rows are only taken between resume and pause: the collection resumes the
// shipper when it starts and pauses it, emptying every queue, when it stops.
type shipper struct {
	endpoint string
	token    string
	machine  string // X-Meridian-Machine: the snapshot's machine_id
	client   *http.Client
	log      *slog.Logger
	now      func() time.Time

	// Set before run: the positions accepted log batches advance, and what
	// a 409 E_HISTORY_OFF calls.
	state        *state
	onHistoryOff func()

	mu     sync.Mutex
	space  *sync.Cond // a waiting source may go on
	active bool
	closed bool
	abort  chan struct{} // closed by pause: drop the batches in flight
	queues map[string]*shipQueue
}

func newShipper(cfg config, client *http.Client) *shipper {
	if client == nil {
		client = newTelemetryClient(cfg.pin)
	}
	s := &shipper{
		endpoint: cfg.url + telemetryPath,
		token:    cfg.token,
		machine:  cfg.machineID,
		client:   client,
		log:      slog.Default(),
		now:      time.Now,
		abort:    make(chan struct{}),
		queues:   map[string]*shipQueue{},
	}
	s.space = sync.NewCond(&s.mu)
	for _, t := range shipTables {
		s.queues[t] = &shipQueue{
			table: t,
			ring:  t == tableHostMetrics || t == tableContainerMetrics,
			kick:  make(chan struct{}, 1),
		}
	}
	return s
}

// newTelemetryClient is the snapshot client with room for a larger body:
// pinned like it, and never following a redirect.
func newTelemetryClient(pin string) *http.Client {
	c := newSnapshotClient(pin)
	c.Timeout = telemetryTimeout
	return c
}

// add queues row for table. Metrics rows never wait: past the ring's size the
// oldest are dropped and counted. Log and HTTP rows wait while their table's
// batch is being retried or too much is pending, which pauses their source
// instead of losing lines. Rows added while the shipper is paused are dropped
// without being counted: Meridian asked for none.
func (s *shipper) add(table string, row any) {
	q := s.queues[table]
	if q == nil {
		s.log.Error("telemetry: row for an unknown table", "table", table)
		return
	}
	line, err := json.Marshal(row)
	if err != nil {
		s.dropped(table, 1)
		return
	}
	qr := queuedRow{line: append(line, '\n')}
	if p, ok := row.(positioned); ok {
		qr.pos, qr.ts = p.position()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !q.ring {
		for s.active && !s.closed && (q.retrying || q.bytes >= maxEventsPending) {
			s.space.Wait()
		}
	}
	if !s.active || s.closed {
		return
	}
	if len(q.rows) == 0 {
		q.first = s.now()
	}
	q.rows = append(q.rows, qr)
	q.bytes += len(qr.line)
	if q.ring {
		s.trimMetrics(q)
	}
	select {
	case q.kick <- struct{}{}:
	default:
	}
}

// trimMetrics keeps the metrics rings within maxMetricsBuffer together: it
// drops the oldest rows of q, the ring just added to, and then of the other
// ring, never q's newest row. Drops count against the table that lost them.
// s.mu is held.
func (s *shipper) trimMetrics(q *shipQueue) {
	rings := []*shipQueue{q}
	total := 0
	for _, r := range s.queues {
		if r.ring {
			total += r.bytes
			if r != q {
				rings = append(rings, r)
			}
		}
	}
	for _, r := range rings {
		keep := 0
		if r == q {
			keep = 1
		}
		n := 0
		for total > maxMetricsBuffer && n < len(r.rows)-keep {
			total -= len(r.rows[n].line)
			r.bytes -= len(r.rows[n].line)
			n++
		}
		if n > 0 {
			if n == len(r.rows) {
				r.rows = nil
			} else {
				r.rows = r.rows[n:]
			}
			r.countDrops(s.now(), int64(n))
		}
	}
}

// dropped counts n rows of table that a source could not ship, for the
// health's rows_dropped_1h.
func (s *shipper) dropped(table string, n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if q := s.queues[table]; q != nil {
		q.countDrops(s.now(), n)
	}
}

// health is each table's last accepted batch, drops in the last hour and
// last error.
func (s *shipper) health() map[string]sourceHealth {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := make(map[string]sourceHealth, len(s.queues))
	for t, q := range s.queues {
		h := sourceHealth{RowsDropped1h: q.dropped1h(now), LastError: q.lastErr}
		if q.lastBatchAt != nil {
			at := *q.lastBatchAt
			h.LastBatchAt = &at
		}
		out[t] = h
	}
	return out
}

// resume starts taking rows.
func (s *shipper) resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = true
	for _, q := range s.queues {
		q.lastErr = "" // what went wrong before the stop is history
	}
}

// pause stops taking rows, empties every queue, drops the batches in flight
// and lets waiting sources go.
func (s *shipper) pause() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = false
	for _, q := range s.queues {
		q.rows, q.bytes, q.retrying = nil, 0, false
	}
	close(s.abort)
	s.abort = make(chan struct{})
	s.space.Broadcast()
}

// run ships each table's batches until ctx ends.
func (s *shipper) run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, q := range s.queues {
		wg.Go(func() {
			for ctx.Err() == nil {
				guard(s.log, "ship "+q.table, func() { s.shipNext(ctx, q) })
			}
		})
	}
	<-ctx.Done()
	s.mu.Lock()
	s.closed = true
	s.space.Broadcast()
	s.mu.Unlock()
	wg.Wait()
}

// shipNext waits for q's next batch and sends it.
func (s *shipper) shipNext(ctx context.Context, q *shipQueue) {
	batch, abort := s.next(ctx, q)
	if len(batch) > 0 {
		s.send(ctx, q, batch, abort)
	}
}

// next waits until q has a batch due and takes it off the queue, with the
// abort channel of its time. It returns nothing once ctx ends.
func (s *shipper) next(ctx context.Context, q *shipQueue) ([]queuedRow, <-chan struct{}) {
	for {
		s.mu.Lock()
		var wait time.Duration = -1 // forever: nothing pending
		if len(q.rows) > 0 {
			wait = shipEvery - s.now().Sub(q.first)
			if wait <= 0 || len(q.rows) >= maxShipRows || q.bytes >= maxShipBytes {
				batch := s.cut(q)
				abort := s.abort
				s.mu.Unlock()
				return batch, abort
			}
		}
		s.mu.Unlock()

		var t *time.Timer
		var timer <-chan time.Time
		if wait >= 0 {
			t = time.NewTimer(wait)
			timer = t.C
		}
		select {
		case <-ctx.Done():
		case <-q.kick:
		case <-timer:
		}
		if t != nil {
			t.Stop()
		}
		if ctx.Err() != nil {
			return nil, nil
		}
	}
}

// cut takes the oldest rows that fit one batch off q. s.mu is held.
func (s *shipper) cut(q *shipQueue) []queuedRow {
	n, size := 0, 0
	for n < len(q.rows) && n < maxShipRows && (n == 0 || size+len(q.rows[n].line) <= maxShipBytes) {
		size += len(q.rows[n].line)
		n++
	}
	batch := make([]queuedRow, n)
	copy(batch, q.rows[:n])
	if n == len(q.rows) {
		q.rows = nil
	} else {
		q.rows = q.rows[n:]
		q.first = s.now()
	}
	q.bytes -= size
	s.space.Broadcast()
	return batch
}

// send posts one batch until Meridian takes it, refuses it, ctx ends or the
// shipper is paused.
func (s *shipper) send(ctx context.Context, q *shipQueue, batch []queuedRow, abort <-chan struct{}) {
	body, err := gzipRows(batch)
	if err != nil {
		s.finish(q, abort, "cannot compress a batch: "+err.Error(), int64(len(batch)))
		return
	}
	id, err := batchID()
	if err != nil {
		s.finish(q, abort, "cannot make a batch ID: "+err.Error(), int64(len(batch)))
		return
	}
	backoff := shipBackoffMin
	for {
		status, after, skipped, detail, err := s.post(ctx, abort, q.table, id, body)
		switch {
		case err == nil && status >= 200 && status <= 299:
			// Before ctx and abort: a batch Meridian took is taken, even as
			// the agent stops, so its positions still move.
			s.accepted(q, abort, batch, skipped)
			return
		case ctx.Err() != nil:
			return
		case aborted(abort):
			s.finish(q, abort, "", 0)
			return
		case err == nil && status == http.StatusConflict:
			s.finish(q, abort, "Meridian's history is off", 0)
			s.log.Info("telemetry: Meridian's history is off; collection stops until Meridian asks for it again", "table", q.table)
			if s.onHistoryOff != nil {
				s.onHistoryOff()
			}
			return
		// 401, 403 and 404 say Meridian or the way to it is set up wrong (a
		// lapsed token, a host check, an old server), not that the rows are:
		// keep them and retry, so nothing is lost once it is put right.
		case err != nil || status == http.StatusTooManyRequests || status >= 500 ||
			status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound:
			msg := ""
			if err != nil {
				msg = err.Error()
			} else {
				msg = fmt.Sprintf("Meridian answered %d%s", status, detail)
			}
			wait := backoff
			if after > 0 {
				wait = after
			}
			backoff = min(backoff*2, shipBackoffMax)
			s.retrying(q, abort, msg)
			if err := waitOrAbort(ctx, abort, wait); err != nil {
				if ctx.Err() == nil {
					s.finish(q, abort, "", 0)
				}
				return
			}
		default:
			msg := fmt.Sprintf("Meridian refused a batch: %d%s", status, detail)
			s.log.Warn("telemetry: batch dropped", "table", q.table, "rows", len(batch), "status", status, "detail", strings.TrimPrefix(detail, ": "))
			s.finish(q, abort, msg, int64(len(batch)))
			return
		}
	}
}

// post sends one attempt of a batch. It reports the status, how long a 429
// or 503 asked to wait, how many rows Meridian skipped as invalid
// (X-Meridian-Skipped on a 204), and a short detail from the answer's body.
func (s *shipper) post(ctx context.Context, abort <-chan struct{}, table, id string, body []byte) (status int, after time.Duration, skipped int64, detail string, err error) {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-abort:
			cancel()
		case <-rctx.Done():
		}
	}()

	req, err := http.NewRequestWithContext(rctx, http.MethodPost, s.endpoint+"?table="+url.QueryEscape(table), bytes.NewReader(body))
	if err != nil {
		return 0, 0, 0, "", err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Content-Type", "application/x-ndjson")
	req.Header.Set("X-Meridian-Batch", id)
	req.Header.Set("X-Meridian-Machine", s.machine)
	req.Header.Set("User-Agent", "meridian-agent/"+version)
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, 0, 0, "", fmt.Errorf("post telemetry: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		detail = errorDetail(raw)
	} else if n, err := strconv.ParseInt(resp.Header.Get("X-Meridian-Skipped"), 10, 64); err == nil && n > 0 {
		skipped = n
	}
	return resp.StatusCode, parseRetryAfter(resp.Header.Get("Retry-After"), s.now()), skipped, detail, nil
}

// errorDetail is ": <code>" from a Meridian error body, or "" when it has none.
func errorDetail(body []byte) string {
	var e struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(body, &e) != nil || e.Code == "" {
		return ""
	}
	return ": " + e.Code[:min(len(e.Code), 64)]
}

// accepted records a delivered batch, counts the rows Meridian skipped in it,
// and moves the saved positions its rows carry. (A skipped row's position
// moves too: sending it again would be skipped again.)
func (s *shipper) accepted(q *shipQueue, abort <-chan struct{}, batch []queuedRow, skipped int64) {
	now := s.now()
	s.mu.Lock()
	q.countDrops(now, skipped)
	at := now.UTC()
	q.lastBatchAt = &at
	q.lastErr = ""
	if s.abort == abort {
		q.retrying = false
	}
	s.space.Broadcast()
	s.mu.Unlock()

	if s.state == nil {
		return
	}
	var moved bool
	for _, r := range batch {
		if r.pos != "" && !r.ts.IsZero() {
			s.state.advance(r.pos, r.ts)
			moved = true
		}
	}
	if moved {
		s.state.save()
	}
}

// retrying marks q's batch as being retried, which holds its sources. A
// batch from before the last pause (abort is no longer current) marks
// nothing: nobody would clear the mark.
func (s *shipper) retrying(q *shipQueue, abort <-chan struct{}, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active || s.abort != abort {
		return
	}
	q.lastErr = msg
	q.retrying = true
}

// finish ends a batch that was not delivered: msg becomes the last error when
// set, and dropped rows are counted.
func (s *shipper) finish(q *shipQueue, abort <-chan struct{}, msg string, dropped int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if msg != "" {
		q.lastErr = msg
	}
	q.countDrops(s.now(), dropped)
	if s.abort == abort {
		q.retrying = false
	}
	s.space.Broadcast()
}

func aborted(abort <-chan struct{}) bool {
	select {
	case <-abort:
		return true
	default:
		return false
	}
}

// waitOrAbort waits d, or returns an error once ctx ends or abort closes.
func waitOrAbort(ctx context.Context, abort <-chan struct{}, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-abort:
		return context.Canceled
	case <-t.C:
		return nil
	}
}

func gzipRows(rows []queuedRow) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	for _, r := range rows {
		if _, err := zw.Write(r.line); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// batchID is 16 random bytes in hex: Meridian's deduplication token, the
// same for every attempt of one batch.
func batchID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
