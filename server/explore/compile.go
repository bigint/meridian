package explore

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/model"
	"github.com/google/uuid"
)

const (
	defaultLimit uint16 = 100
	maxLimit     uint16 = 1000
)

// How far back from the newest row a page's cutoff is looked for first, in seconds.
var lookBack = [2]int64{3600, 86_400}

// paging is how many rows a page has, and the cursor it starts after.
type paging struct {
	Limit  uint16
	Cursor *cursor
}

func checkPaging(req *model.QueryRequest) (paging, error) {
	limit := defaultLimit
	if req.Limit != nil && *req.Limit != 0 {
		n := *req.Limit
		if n < 1 || n > int64(maxLimit) {
			message := fmt.Sprintf("limit is 1 to %d rows a page", maxLimit)
			return paging{}, model.QueryError{Code: model.QueryErrorCodePage, Message: message}
		}
		limit = uint16(n)
	}
	checked := paging{Limit: limit}
	if req.Before != "" {
		cur, err := decodeCursor(req.Before)
		if err != nil {
			return paging{}, err
		}
		checked.Cursor = &cur
	}
	return checked, nil
}

type plan struct {
	Source model.QuerySource
	Binds  binds
	Cond   string
	Paged  string
	From   int64
	// In nanoseconds: the range's start, and its end or the cursor's row.
	Oldest int64
	Newest int64
	Paging paging
}

// newPlan checks a request and builds its conditions.
func newPlan(f *model.QueryRequest, project *uuid.UUID, from time.Time, to time.Time) (plan, error) {
	checked, err := checkPaging(f)
	if err != nil {
		return plan{}, err
	}
	binds := newBinds()
	cond := condition(&binds, f, project, from, to)
	paged := cond
	newest := nanos(to)
	if cur := checked.Cursor; cur != nil {
		// Rows sharing the cursor's timestamp are told apart by hash, computed only for them.
		ts := binds.Int64(cur.Ts)
		hash := binds.Uint64(cur.Hash)
		paged = paged + "\n  AND ts <= fromUnixTimestamp64Nano(" + ts + ")" +
			"\n  AND (ts < fromUnixTimestamp64Nano(" + ts + ") OR " + rowHash(f.Source) + " <= " + hash + ")"
		newest = cur.Ts
	}
	return plan{
		Source: f.Source,
		Binds:  binds,
		Cond:   cond,
		Paged:  paged,
		From:   from.Unix(),
		Oldest: nanos(from),
		Newest: newest,
		Paging: checked,
	}, nil
}

// want is the limit, one more to tell if there are more, and the cursor's rows earlier pages
// returned.
func (p *plan) want() uint32 {
	want := uint32(p.Paging.Limit) + 1
	if p.Paging.Cursor != nil {
		want += uint32(p.Paging.Cursor.Dup)
	}
	return want
}

// LookBack is where to look for the cutoff, nearest first: a page's rows are usually near its
// newest. A nil is the whole range.
func (p *plan) LookBack() []*int64 {
	var out []*int64
	for _, secs := range lookBack {
		since := saturatingSub(p.Newest, secs*1_000_000_000)
		if since > p.Oldest {
			out = append(out, &since)
		}
	}
	return append(out, nil)
}

func saturatingSub(a, b int64) int64 {
	if b > 0 && a < math.MinInt64+b {
		return math.MinInt64
	}
	return a - b
}

// CutoffSQL reads only timestamps and filter columns, so RowsSQL hashes whole rows for that
// stretch alone. Rows since since are all the newest, so their cutoff is the whole range's.
func (p *plan) CutoffSQL(since *int64) (string, clickhouse.Params) {
	b := p.Binds.Clone()
	cond := p.Paged
	if since != nil {
		cond = cond + "\n  AND ts >= fromUnixTimestamp64Nano(" + b.Int64(*since) + ")"
	}
	table := table(p.Source)
	offset := b.Uint32(p.want() - 1)
	sql := "SELECT toUnixTimestamp64Nano(ts) AS t\nFROM " + table + "\nWHERE " + cond +
		"\nORDER BY ts DESC\nLIMIT 1 OFFSET " + offset
	return sql, b.params
}

// RowsSQL reads the page's rows, from cutoff on when there is one.
func (p *plan) RowsSQL(cutoff *int64) (string, clickhouse.Params) {
	b := p.Binds.Clone()
	cond := p.Paged
	if cutoff != nil {
		cond = cond + "\n  AND ts >= fromUnixTimestamp64Nano(" + b.Int64(*cutoff) + ")"
	}
	limit := b.Uint32(p.want())
	sql := "SELECT toUnixTimestamp64Nano(ts) AS row_ts, " + rowHash(p.Source) + " AS row_hash, " +
		selects(p.Source) + "\nFROM " + table(p.Source) + "\nWHERE " + cond +
		"\nORDER BY row_ts DESC, row_hash DESC\nLIMIT " + limit
	return sql, b.params
}

// HistogramSQL counts the range's rows per step and group.
func (p *plan) HistogramSQL(step int64) (string, clickhouse.Params) {
	b := p.Binds.Clone()
	from := b.Int64(p.From)
	stepParam := b.Int64(step)
	sql := "SELECT intDiv(toInt64(toUnixTimestamp(ts)) - " + from + ", " + stepParam + ") AS b, " +
		group(p.Source) + " AS g, toInt64(count()) AS n\nFROM " + table(p.Source) +
		"\nWHERE " + p.Cond + "\nGROUP BY b, g ORDER BY b, g"
	return sql, b.params
}

func condition(b *binds, f *model.QueryRequest, project *uuid.UUID, from time.Time, to time.Time) string {
	parts := []string{
		"ts >= fromUnixTimestamp64Nano(" + b.Int64(nanos(from)) + ")",
		"ts < fromUnixTimestamp64Nano(" + b.Int64(nanos(to)) + ")",
	}
	id := func(id *uuid.UUID) (uuid.UUID, bool) {
		if id == nil || *id == uuid.Nil {
			return uuid.Nil, false
		}
		return *id, true
	}
	service, byService := id(f.Service)
	// A service's rows by its id alone: those from before it moved project keep the old one.
	if project, ok := id(project); ok && !byService {
		parts = append(parts, "project_id = "+b.UUID(project))
	}
	if byService {
		parts = append(parts, "service_id = "+b.UUID(service))
	}
	if deployment, ok := id(f.Deployment); ok {
		parts = append(parts, "deployment_id = "+b.UUID(deployment))
	}
	logs := f.Source == model.QuerySourceLogs
	if server, ok := id(f.Server); ok {
		parts = append(parts, "server_id = "+b.UUID(server))
	}
	if replica := strings.TrimSpace(f.Replica); replica != "" {
		parts = append(parts, "startsWith(replica, "+b.Str(replica)+")")
	}
	if logs && len(f.Levels) > 0 {
		levels := make([]string, 0, len(f.Levels))
		for _, level := range f.Levels {
			levels = append(levels, levelName(level))
		}
		parts = append(parts, "has("+b.Strings(levels)+", level)")
	}
	if f.Source == model.QuerySourceLogs && f.Stream != nil {
		parts = append(parts, "stream = "+b.Str(streamName(*f.Stream)))
	}
	if f.Source == model.QuerySourceHTTP && len(f.Status) > 0 {
		var classes []string
		for _, class := range f.Status {
			lo := b.Uint16(statusLow(class))
			hi := b.Uint16(statusLow(class) + 100)
			classes = append(classes, "(status >= "+lo+" AND status < "+hi+")")
		}
		parts = append(parts, "("+strings.Join(classes, " OR ")+")")
	}
	// Both sides lowered, in the shape the column's n-gram index serves.
	if search := strings.TrimSpace(f.Search); search != "" {
		parts = append(parts, "lowerUTF8("+searchCol(f.Source)+") LIKE concat('%', lowerUTF8("+
			b.Str(escapeLike(search))+"), '%')")
	}
	return strings.Join(parts, "\n  AND ")
}

func escapeLike(word string) string {
	var out strings.Builder
	for _, c := range word {
		if c == '\\' || c == '%' || c == '_' {
			out.WriteByte('\\')
		}
		out.WriteRune(c)
	}
	return out.String()
}

// nanos is t in Unix nanoseconds, or the largest when it doesn't fit.
func nanos(t time.Time) int64 {
	secs := t.Unix()
	if secs > math.MaxInt64/1_000_000_000 || secs < math.MinInt64/1_000_000_000 {
		return math.MaxInt64
	}
	nanos := secs*1_000_000_000 + int64(t.Nanosecond())
	if secs > 0 && nanos < 0 {
		return math.MaxInt64
	}
	return nanos
}
