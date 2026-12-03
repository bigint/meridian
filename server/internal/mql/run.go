package mql

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/history"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// Request is a query to run over a range, in a project or (ProjectID 0) the
// fleet.
type Request struct {
	ProjectID int64
	Query     string
	From, To  time.Time
	Page      Page
	// NoHistogram skips the histogram's read: Buckets stays empty.
	NoHistogram bool
}

// Result is a page of rows, newest first, and the histogram of every row
// the query keeps in the range.
type Result struct {
	Source   string
	Columns  []string
	Rows     []map[string]any
	Before   string     // the cursor for older rows, when there are more
	After    string     // the cursor for newer rows: the newest row's
	Oldest   *time.Time // the range's start, once the page reaches it
	From, To time.Time  // the range read, after shortening
	Step     time.Duration
	Buckets  []Bucket
	Warnings []string
}

// Bucket is one step of the histogram: its start in Unix seconds and the
// rows in it by level or status class.
type Bucket struct {
	T      int64
	Counts map[string]uint64
}

// HistogramBars is about how many steps a histogram has.
const HistogramBars = 60

// row is a row as Compile selects it; a source fills only its own fields.
type row struct {
	TS           int64             `json:"row_ts"`
	Hash         uint64            `json:"row_hash"`
	ServerID     int64             `json:"server_id"`
	ServiceID    int64             `json:"service_id"`
	DeploymentID int64             `json:"deployment_id"`
	Replica      string            `json:"replica"`
	Stream       string            `json:"stream"`
	Level        string            `json:"level"`
	Message      string            `json:"message"`
	Attributes   map[string]string `json:"attributes"`
	Method       string            `json:"method"`
	Host         string            `json:"host"`
	Path         string            `json:"path"`
	Query        string            `json:"query"`
	Status       uint16            `json:"status"`
	DurationUS   uint64            `json:"duration_us"`
	RxBytes      uint64            `json:"rx_bytes"`
	TxBytes      uint64            `json:"tx_bytes"`
	ClientIP     string            `json:"client_ip"`
	Country      string            `json:"country"`
	UserAgent    string            `json:"user_agent"`
	Proto        string            `json:"proto"`
	CFRay        string            `json:"cf_ray"`
}

type cell struct {
	B int64  `json:"b"`
	G string `json:"g"`
	N uint64 `json:"n"`
}

// MaxAhead is how far past now a range may end.
const MaxAhead = time.Hour

// Run parses and runs req: a page of rows and the histogram. A query or
// request that can't be answered as written is an *Error; ClickHouse's
// own failures come back as they are.
func Run(ctx context.Context, ch *clickhouse.Client, st *store.Store, req Request) (Result, error) {
	q, err := Parse(req.Query)
	if err != nil {
		return Result{}, err
	}
	if _, _, _, err := checkPage(req.Page); err != nil {
		return Result{}, err
	}
	s := sources[q.Source]
	now := time.Now().UTC()
	from, to := req.From.UTC(), req.To.UTC()
	switch {
	case !from.Before(to):
		return Result{}, &Error{Code: ERange, Message: "from must be before to", Pos: -1}
	case to.After(now.Add(MaxAhead)):
		return Result{}, &Error{Code: ERange, Message: "to can be at most an hour from now", Pos: -1}
	}
	r, err := history.Retention(ctx, st)
	if err != nil {
		return Result{}, err
	}
	out := Result{Source: q.Source, Columns: Columns(q.Source), Rows: []map[string]any{}, Warnings: []string{}}
	from, warnings := history.Shorten([]string{s.table}, from, now, time.Second, r)
	if !from.Before(to) {
		return Result{}, &Error{Code: ERange, Pos: -1, Message: fmt.Sprintf(
			"%s is kept for %d days, and this range ends before then. Pick a range after %s.",
			s.table, history.KeptDays(s.table, r), from.Format(time.RFC3339))}
	}
	out.Warnings = append(out.Warnings, warnings...)
	out.From, out.To = from, to

	scope, err := loadScope(ctx, st, req.ProjectID)
	if err != nil {
		return Result{}, err
	}
	plan, err := Prepare(q, scope, from, to, req.Page)
	if err != nil {
		return Result{}, err
	}
	span := int64(to.Sub(from).Round(time.Second) / time.Second)
	stepSec := max(1, (span+HistogramBars-1)/HistogramBars)
	out.Step = time.Duration(stepSec) * time.Second

	// The histogram runs beside the page; a failed page stops it.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var cells []cell
	histDone := make(chan error, 1)
	go func() {
		if req.NoHistogram {
			histDone <- nil
			return
		}
		sql, params := plan.HistogramSQL(out.Step)
		histDone <- ch.Query(ctx, sql, params, &cells)
	}()
	rows, rowsErr := readPage(ctx, ch, plan)
	if rowsErr != nil {
		cancel()
	}
	histErr := <-histDone
	if err := readErr(rowsErr, histErr); err != nil {
		return Result{}, err
	}

	// The histogram: every step of the range, counts by group.
	n := (span + stepSec - 1) / stepSec
	if req.NoHistogram {
		n = 0
	}
	out.Buckets = make([]Bucket, n)
	for i := range out.Buckets {
		out.Buckets[i] = Bucket{T: from.Unix() + int64(i)*stepSec, Counts: map[string]uint64{}}
	}
	for _, c := range cells {
		if c.B >= 0 && c.B < n {
			out.Buckets[c.B].Counts[c.G] += c.N
		}
	}

	// The page, in the order it was read: the rows at the cursor that
	// earlier pages returned are dropped, then the one past the limit.
	cur := plan.cur
	if cur != nil {
		for skip := cur.Dup; skip > 0 && len(rows) > 0 && rows[0].TS == cur.TS && rows[0].Hash == cur.Hash; skip-- {
			rows = rows[1:]
		}
	}
	more := len(rows) > plan.limit
	if more {
		rows = rows[:plan.limit]
	}
	var first, last string // cursors for each end, in read order
	if len(rows) > 0 {
		first, last = cursorAt(rows, 0, cur), cursorAt(rows, len(rows)-1, cur)
	}
	if plan.after {
		slices.Reverse(rows)
		out.After, out.Before = cmp.Or(last, req.Page.After), first
	} else {
		out.After = first
		if more {
			out.Before = last
		} else {
			out.Oldest = &from
		}
	}
	names := history.NewLabeler(st)
	for _, r := range rows {
		m, err := toRow(ctx, names, q.Source, r)
		if err != nil {
			return Result{}, err
		}
		out.Rows = append(out.Rows, m)
	}
	return out, nil
}

// readPage reads the page's rows: first the timestamp of the last row it
// could need, then whole rows from there on.
func readPage(ctx context.Context, ch *clickhouse.Client, plan *Plan) ([]row, error) {
	var cut []struct {
		T int64 `json:"t"`
	}
	sql, params := plan.CutoffSQL()
	if err := ch.Query(ctx, sql, params, &cut); err != nil {
		return nil, err
	}
	var bound *int64
	if len(cut) > 0 {
		bound = &cut[0].T
	}
	var rows []row
	sql, params = plan.RowsSQL(bound)
	if err := ch.Query(ctx, sql, params, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// cursorAt is the cursor for rows[i]: how many rows with its timestamp and
// hash this page holds, and the earlier pages if cur is the same row.
func cursorAt(rows []row, i int, cur *Cursor) string {
	c := Cursor{TS: rows[i].TS, Hash: rows[i].Hash}
	n := 0
	for _, r := range rows {
		if r.TS == c.TS && r.Hash == c.Hash {
			n++
		}
	}
	if cur != nil && cur.TS == c.TS && cur.Hash == c.Hash {
		n += int(cur.Dup)
	}
	c.Dup = uint16(min(n, math.MaxUint16))
	return c.String()
}

// readErr is the first of the reads' errors. A limit ClickHouse hit, or a
// query it refused, is an *Error that says what to change; ClickHouse's own
// words aren't passed on. Anything else, such as ClickHouse not answering,
// comes back as it is.
func readErr(errs ...error) error {
	for _, err := range errs {
		if err == nil || errors.Is(err, context.Canceled) {
			continue
		}
		msg := err.Error()
		switch {
		case errors.Is(err, clickhouse.ErrTooLarge):
			return &Error{Code: ELimit, Pos: -1, Message: "The page is too large to read. Narrow the range or add a filter, such as service=…"}
		case strings.Contains(msg, "TIMEOUT_EXCEEDED"):
			return &Error{Code: ELimit, Pos: -1, Message: "The query ran past 15 seconds. Narrow the range or add a filter, such as service=…"}
		case strings.Contains(msg, "MEMORY_LIMIT_EXCEEDED"):
			return &Error{Code: ELimit, Pos: -1, Message: "The query needed more than 1 GiB of memory. Narrow the range or add a filter, such as service=…"}
		case strings.Contains(msg, "CANNOT_COMPILE_REGEXP"):
			return &Error{Code: EBadValue, Pos: -1, Message: "ClickHouse can't use one of this query's regular expressions. Simplify it."}
		case strings.Contains(msg, "TOO_MANY_ROWS"), strings.Contains(msg, "TOO_MANY_BYTES"), strings.Contains(msg, "QUERY_IS_TOO_LARGE"),
			strings.Contains(msg, "TOO_DEEP"), strings.Contains(msg, "TOO_BIG_AST"), strings.Contains(msg, "TOO_LARGE"):
			return &Error{Code: ELimit, Pos: -1, Message: "The query is too large for ClickHouse. Narrow the range or use fewer terms."}
		}
		return err
	}
	return nil
}

// loadScope is the scope of a project (or the fleet): the names its
// service and server values may use.
func loadScope(ctx context.Context, st *store.Store, projectID int64) (Scope, error) {
	q := db.New(st.ReadDB())
	sc := Scope{ProjectID: projectID, Services: map[string][]int64{}, Servers: map[string][]int64{}}
	if projectID > 0 {
		own, err := q.ListServicesOfProject(ctx, projectID)
		if err != nil {
			return Scope{}, err
		}
		for _, s := range own {
			sc.Services[s.Name] = append(sc.Services[s.Name], s.ID)
		}
	} else {
		svcs, err := q.ListServiceNames(ctx)
		if err != nil {
			return Scope{}, err
		}
		for _, s := range svcs {
			sc.Services[s.Name] = append(sc.Services[s.Name], s.ID)
		}
	}
	srvs, err := q.ListServerNames(ctx)
	if err != nil {
		return Scope{}, err
	}
	for _, s := range srvs {
		sc.Servers[s.Name] = append(sc.Servers[s.Name], s.ID)
	}
	return sc, nil
}

// toRow is r as the API returns it: its id (also its cursor), its time with
// nanoseconds, and its source's fields, with services and servers named as
// history names them, next to their ids.
func toRow(ctx context.Context, names *history.Labeler, src string, r row) (map[string]any, error) {
	service, err := names.Service(ctx, r.ServiceID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"id":         Cursor{TS: r.TS, Hash: r.Hash, Dup: 1}.String(),
		"ts":         time.Unix(0, r.TS).UTC().Format(time.RFC3339Nano),
		"service":    service,
		"service_id": r.ServiceID,
		"deployment": r.DeploymentID,
	}
	if src == SourceBuildLogs {
		out["level"] = r.Level
		out["message"] = r.Message
		return out, nil
	}
	server, err := names.Server(ctx, r.ServerID)
	if err != nil {
		return nil, err
	}
	out["server"], out["server_id"] = server, r.ServerID
	out["replica"] = r.Replica
	switch src {
	case SourceLogs:
		out["level"] = r.Level
		out["stream"] = r.Stream
		out["message"] = r.Message
		if r.Attributes == nil {
			r.Attributes = map[string]string{}
		}
		out["attributes"] = r.Attributes
	case SourceHTTP:
		out["status"] = r.Status
		out["method"] = r.Method
		out["host"] = r.Host
		out["path"] = r.Path
		out["query"] = r.Query
		out["duration_us"] = r.DurationUS
		out["client_ip"] = r.ClientIP
		out["country"] = r.Country
		out["user_agent"] = r.UserAgent
		out["proto"] = r.Proto
		out["rx_bytes"] = r.RxBytes
		out["tx_bytes"] = r.TxBytes
		out["cf_ray"] = r.CFRay
	}
	return out, nil
}
