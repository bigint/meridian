package explore

// Every value reaches ClickHouse as a query parameter; the SQL text holds only names from
// fields.go.

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/history"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/store"
)

const histogramBars = 60

// The seconds of the first and last moments a time can be.
const (
	minUnix = -377_705_116_800
	maxUnix = 253_402_300_799
)

// queryFailed is a request to change: it answers 422 with the model.QueryError as its body.
func queryFailed(code model.QueryErrorCode, message string) error {
	return model.NewQueryError(code, message)
}

func storeFailed(err error) error {
	return fmt.Errorf("read the store: %w", err)
}

// Run reads a page of rows and a histogram. A request to change is a model.QueryError; a
// ClickHouse failure wraps ClickHouse's error.
func Run(ctx context.Context, ch *clickhouse.Client, st *store.Store, project *uuid.UUID, req model.QueryRequest) (model.QueryResult, error) {
	source := req.Source
	histogram := req.Histogram == nil || *req.Histogram
	from, to, warnings, err := window(ctx, st, source, req.From, req.To)
	if err != nil {
		return model.QueryResult{}, err
	}
	plan, err := newPlan(&req, project, from, to)
	if err != nil {
		return model.QueryResult{}, err
	}
	span := to.Unix() - from.Unix()
	step := max((span+histogramBars-1)/histogramBars, 1)

	// The histogram is read beside the page; either failing stops both.
	var rows []row
	var cells []cell
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		read, err := readPage(groupCtx, ch, &plan, source)
		rows = read
		return err
	})
	if histogram {
		group.Go(func() error {
			sql, params := plan.HistogramSQL(step)
			return ch.Query(groupCtx, sql, params, &cells)
		})
	}
	if err := group.Wait(); err != nil {
		return model.QueryResult{}, readError(err)
	}
	steps := int64(0)
	if histogram {
		steps = (span + step - 1) / step
	}
	buckets := buckets(cells, from.Unix(), step, steps)

	page := paged(rows, &plan, from.Unix())
	names := history.NewLabeler(st)
	out := make([]map[string]any, 0, len(page.Rows))
	for _, row := range page.Rows {
		value, err := row.toJSON(ctx, names)
		if err != nil {
			return model.QueryResult{}, storeFailed(err)
		}
		out = append(out, value)
	}
	return model.QueryResult{
		Source:    source,
		Rows:      out,
		Before:    page.Before,
		Oldest:    page.Oldest,
		From:      from.Unix(),
		To:        to.Unix(),
		Histogram: model.QueryHistogram{Step: step, Buckets: buckets},
		Warnings:  warnings,
	}, nil
}

// window is the range to read, shortened to what the source's table keeps.
func window(ctx context.Context, st *store.Store, source model.QuerySource, from int64, to int64) (time.Time, time.Time, []model.HistoryWarning, error) {
	table := table(source)
	now := time.Now()
	if from >= to {
		return time.Time{}, time.Time{}, nil, queryFailed(model.QueryErrorCodeRange, "from must be before to")
	}
	retention, err := clickhouse.SavedRetention(ctx, st)
	if err != nil {
		return time.Time{}, time.Time{}, nil, storeFailed(err)
	}
	from, warnings := history.Shorten([]string{table}, from, now.Unix(), 1, retention)
	fromTime, err := unix(from)
	if err != nil {
		return time.Time{}, time.Time{}, nil, err
	}
	toTime, err := unix(to)
	if err != nil {
		return time.Time{}, time.Time{}, nil, err
	}
	if from >= to {
		message := fmt.Sprintf(
			"%s is kept for %d days, and this range ends before then. Pick a range after %s.",
			table, clickhouse.KeptDays(table, retention), fromTime.Format(time.RFC3339Nano),
		)
		return time.Time{}, time.Time{}, nil, queryFailed(model.QueryErrorCodeRange, message)
	}
	return fromTime, toTime, warnings, nil
}

func buckets(cells []cell, from int64, step int64, steps int64) []model.QueryBucket {
	buckets := make([]model.QueryBucket, 0, steps)
	for i := range steps {
		buckets = append(buckets, model.QueryBucket{T: from + i*step, Counts: map[string]int64{}})
	}
	for _, cell := range cells {
		if cell.B < 0 || cell.B >= int64(len(buckets)) {
			continue
		}
		buckets[cell.B].Counts[cell.G] += cell.N
	}
	return buckets
}

// page is the rows a page shows, and where the next one starts or that there is none.
type page struct {
	Rows   []row
	Before *string
	Oldest *int64
}

// paged drops the cursor's rows earlier pages returned, then the one past the limit.
func paged(rows []row, plan *plan, from int64) page {
	paging := plan.Paging
	if cur := paging.Cursor; cur != nil {
		for range cur.Dup {
			if len(rows) == 0 || rows[0].Ts != cur.Ts || rows[0].Hash != cur.Hash {
				break
			}
			rows = rows[1:]
		}
	}
	more := len(rows) > int(paging.Limit)
	if more {
		rows = rows[:paging.Limit]
	}
	out := page{Rows: rows}
	if more {
		before := cursorAt(rows, len(rows)-1, paging.Cursor)
		out.Before = &before
	} else {
		out.Oldest = &from
	}
	return out
}

func unix(secs int64) (time.Time, error) {
	if secs < minUnix || secs > maxUnix {
		return time.Time{}, queryFailed(model.QueryErrorCodeRange, "the time is out of range")
	}
	return time.Unix(secs, 0).UTC(), nil
}

func readPage(ctx context.Context, ch *clickhouse.Client, plan *plan, source model.QuerySource) ([]row, error) {
	type cut struct {
		T int64 `json:"t"`
	}
	var cutoff *int64
	for _, since := range plan.LookBack() {
		sql, params := plan.CutoffSQL(since)
		var found []cut
		if err := ch.Query(ctx, sql, params, &found); err != nil {
			return nil, err
		}
		if len(found) > 0 {
			cutoff = &found[0].T
			break
		}
	}
	sql, params := plan.RowsSQL(cutoff)
	if source == model.QuerySourceHTTP {
		var read []httpRow
		if err := ch.Query(ctx, sql, params, &read); err != nil {
			return nil, err
		}
		rows := make([]row, 0, len(read))
		for _, r := range read {
			rows = append(rows, r.row())
		}
		return rows, nil
	}
	var read []logRow
	if err := ch.Query(ctx, sql, params, &read); err != nil {
		return nil, err
	}
	rows := make([]row, 0, len(read))
	for _, r := range read {
		rows = append(rows, r.row())
	}
	return rows, nil
}

func cursorAt(rows []row, i int, cur *cursor) string {
	row := rows[i]
	n := 0
	for _, r := range rows {
		if r.Ts == row.Ts && r.Hash == row.Hash {
			n++
		}
	}
	if cur != nil && cur.Ts == row.Ts && cur.Hash == row.Hash {
		n += int(cur.Dup)
	}
	return cursor{Ts: row.Ts, Hash: row.Hash, Dup: uint16(min(n, 65535))}.Encode()
}

// readError: ClickHouse's own words aren't passed on; a limit it hit says what to change.
func readError(err error) error {
	if limit, ok := clickhouse.LimitOf(err); ok {
		return queryFailed(model.QueryErrorCodeLimit, limit.String()+" Narrow the range or pick a service.")
	}
	return fmt.Errorf("read clickhouse: %w", err)
}

type cell struct {
	B int64  `json:"b"`
	G string `json:"g"`
	N int64  `json:"n"`
}

// field is one of a source's own columns, in the order a row lists them.
type field struct {
	Key   string
	Value any
}

// row is what logs and requests share; each source's own columns are in Fields.
type row struct {
	Ts           int64
	Hash         uint64
	ServerID     uuid.UUID
	ServiceID    uuid.UUID
	DeploymentID uuid.UUID
	Replica      string
	Fields       []field
}

type logRow struct {
	RowTs        int64             `json:"row_ts"`
	RowHash      uint64            `json:"row_hash"`
	ServerID     uuid.UUID         `json:"server_id"`
	ServiceID    uuid.UUID         `json:"service_id"`
	DeploymentID uuid.UUID         `json:"deployment_id"`
	Replica      string            `json:"replica"`
	Stream       string            `json:"stream"`
	Level        string            `json:"level"`
	Message      string            `json:"message"`
	Attributes   map[string]string `json:"attributes"`
}

func (r logRow) row() row {
	return row{
		Ts:           r.RowTs,
		Hash:         r.RowHash,
		ServerID:     r.ServerID,
		ServiceID:    r.ServiceID,
		DeploymentID: r.DeploymentID,
		Replica:      r.Replica,
		Fields: []field{
			{"level", r.Level},
			{"stream", r.Stream},
			{"message", r.Message},
			{"attributes", r.Attributes},
		},
	}
}

type httpRow struct {
	RowTs        int64     `json:"row_ts"`
	RowHash      uint64    `json:"row_hash"`
	ServerID     uuid.UUID `json:"server_id"`
	ServiceID    uuid.UUID `json:"service_id"`
	DeploymentID uuid.UUID `json:"deployment_id"`
	Replica      string    `json:"replica"`
	Method       string    `json:"method"`
	Host         string    `json:"host"`
	Path         string    `json:"path"`
	Query        string    `json:"query"`
	Status       uint16    `json:"status"`
	DurationUs   uint64    `json:"duration_us"`
	RxBytes      uint64    `json:"rx_bytes"`
	TxBytes      uint64    `json:"tx_bytes"`
	ClientIP     string    `json:"client_ip"`
	Country      string    `json:"country"`
	UserAgent    string    `json:"user_agent"`
	Proto        string    `json:"proto"`
	CfRay        string    `json:"cf_ray"`
	Trace        string    `json:"trace"`
}

func (r httpRow) row() row {
	return row{
		Ts:           r.RowTs,
		Hash:         r.RowHash,
		ServerID:     r.ServerID,
		ServiceID:    r.ServiceID,
		DeploymentID: r.DeploymentID,
		Replica:      r.Replica,
		Fields: []field{
			{"status", r.Status},
			{"method", r.Method},
			{"host", r.Host},
			{"path", r.Path},
			{"query", r.Query},
			{"duration_us", r.DurationUs},
			{"client_ip", r.ClientIP},
			{"country", r.Country},
			{"user_agent", r.UserAgent},
			{"proto", r.Proto},
			{"rx_bytes", r.RxBytes},
			{"tx_bytes", r.TxBytes},
			{"cf_ray", r.CfRay},
			{"trace", r.Trace},
		},
	}
}

// toJSON is the row as the web shows it: id (its cursor), ts, service, service_id and
// deployment, server, server_id and replica, then the source's own columns.
func (r row) toJSON(ctx context.Context, names *history.Labeler) (map[string]any, error) {
	ts := time.Unix(0, r.Ts).UTC().Format(time.RFC3339Nano)
	id := cursor{Ts: r.Ts, Hash: r.Hash, Dup: 1}.Encode()
	service, err := names.Service(ctx, r.ServiceID)
	if err != nil {
		return nil, err
	}
	server, err := names.Server(ctx, r.ServerID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"id":         id,
		"ts":         ts,
		"service":    service,
		"service_id": r.ServiceID,
		"deployment": r.DeploymentID,
		"server":     server,
		"server_id":  r.ServerID,
		"replica":    r.Replica,
	}
	for _, field := range r.Fields {
		out[field.Key] = field.Value
	}
	return out, nil
}
