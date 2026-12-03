package mql

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Scope is whose rows a query reads, and the names its service and server
// values may use.
type Scope struct {
	ProjectID int64              // 0 is the fleet
	Services  map[string][]int64 // name → ids: in the fleet two projects may share a name
	Servers   map[string][]int64
}

// Page is which page of rows to read: the rows older than Before, the rows
// newer than After, or the newest; at most Limit of them.
type Page struct {
	Before, After string // opaque cursors from an earlier page
	Limit         int    // 1 to MaxLimit; 0 is DefaultLimit
}

// Page sizes.
const (
	DefaultLimit = 100
	MaxLimit     = 1000
)

// Cursor is a row's place in the order rows are read in: newest first, and
// rows with the same timestamp by a hash of their contents. Dup is how many
// rows with exactly this timestamp and hash the pages so far returned, so
// rows that are identical in every column are each returned once.
type Cursor struct {
	TS   int64 // Unix nanoseconds
	Hash uint64
	Dup  uint16
}

func (c Cursor) String() string {
	var b [18]byte
	binary.BigEndian.PutUint64(b[:8], uint64(c.TS))
	binary.BigEndian.PutUint64(b[8:16], c.Hash)
	binary.BigEndian.PutUint16(b[16:], c.Dup)
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// ParseCursor reads a cursor that String wrote. One without a count (16
// bytes) stands for its one row.
func ParseCursor(name, s string) (Cursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || (len(b) != 16 && len(b) != 18) {
		return Cursor{}, &Error{Code: EPage, Message: name + " isn't a cursor from an earlier page", Pos: -1}
	}
	c := Cursor{TS: int64(binary.BigEndian.Uint64(b[:8])), Hash: binary.BigEndian.Uint64(b[8:16]), Dup: 1}
	if len(b) == 18 {
		c.Dup = binary.BigEndian.Uint16(b[16:])
	}
	return c, nil
}

// sqlOps are the comparison operators as SQL writes them.
var sqlOps = map[string]string{"=": "=", "!=": "!=", ">": ">", ">=": ">=", "<": "<", "<=": "<="}

// builder puts a query together, keeping every value as a parameter.
type builder struct {
	params map[string]any
	n      int
}

func newBuilder() *builder { return &builder{params: map[string]any{}} }

// param adds v and returns its placeholder; typ is always a constant.
func (b *builder) param(typ string, v any) string {
	name := "p" + strconv.Itoa(b.n)
	b.n++
	b.params[name] = v
	return "{" + name + ":" + typ + "}"
}

// fork is a copy of b to add one query's own parameters to.
func (b *builder) fork() *builder {
	return &builder{params: maps.Clone(b.params), n: b.n}
}

// checkPage is page's limit, and its cursor if it has one.
func checkPage(page Page) (limit int, cur *Cursor, after bool, err error) {
	limit = page.Limit
	if limit == 0 {
		limit = DefaultLimit
	}
	if limit < 1 || limit > MaxLimit {
		return 0, nil, false, &Error{Code: EPage, Message: fmt.Sprintf("limit is 1 to %d rows a page", MaxLimit), Pos: -1}
	}
	switch {
	case page.Before != "" && page.After != "":
		return 0, nil, false, &Error{Code: EPage, Message: "send before or after, not both", Pos: -1}
	case page.Before != "":
		c, err := ParseCursor("before", page.Before)
		return limit, &c, false, err
	case page.After != "":
		c, err := ParseCursor("after", page.After)
		return limit, &c, true, err
	}
	return limit, nil, false, nil
}

// Plan is a query compiled once for a range, a scope and a page: the
// condition every read of it shares, and the reads made from it.
type Plan struct {
	src   source
	b     *builder // the condition's parameters
	where string   // range, scope, filter and search
	paged string   // where, and past the cursor
	from  time.Time
	limit int
	cur   *Cursor
	after bool
}

// Prepare compiles q for from..to in scope and page: its filter once,
// whatever reads are made from it.
func Prepare(q *Query, scope Scope, from, to time.Time, page Page) (*Plan, error) {
	limit, cur, after, err := checkPage(page)
	if err != nil {
		return nil, err
	}
	b := newBuilder()
	where, err := b.where(q, scope, from, to)
	if err != nil {
		return nil, err
	}
	p := &Plan{src: sources[q.Source], b: b, where: where, paged: where, from: from, limit: limit, cur: cur, after: after}
	if cur != nil {
		// From the cursor's row on, its own timestamp included: the rows
		// sharing it are told apart by their hash, which is worked out only
		// for them (and and or don't evaluate what they don't need).
		ts, h := b.param("Int64", cur.TS), b.param("UInt64", cur.Hash)
		cmp, bound := "<=", "<"
		if after {
			cmp, bound = ">=", ">"
		}
		p.paged += "\n  AND ts " + cmp + " fromUnixTimestamp64Nano(" + ts + ")" +
			"\n  AND (ts " + bound + " fromUnixTimestamp64Nano(" + ts + ") OR " + p.src.hash + " " + cmp + " " + h + ")"
	}
	return p, nil
}

// dir is the order the page is read in.
func (p *Plan) dir() string {
	if p.after {
		return "ASC"
	}
	return "DESC"
}

// want is how many rows a page reads: the limit, one more to tell whether
// there are more, and the rows at the cursor that earlier pages returned.
func (p *Plan) want() int {
	n := p.limit + 1
	if p.cur != nil {
		n += int(p.cur.Dup)
	}
	return n
}

// CutoffSQL is the query for the timestamp of the last row the page could
// need: t, in Unix nanoseconds, or no row when the range holds fewer. It
// reads only timestamps and the filter's columns, so RowsSQL can then hash
// and read whole rows for that stretch alone.
func (p *Plan) CutoffSQL() (string, map[string]any) {
	b := p.b.fork()
	sql := "SELECT toUnixTimestamp64Nano(ts) AS t" +
		"\nFROM " + p.src.table +
		"\nWHERE " + p.paged +
		"\nORDER BY ts " + p.dir() +
		"\nLIMIT 1 OFFSET " + b.param("UInt32", p.want()-1)
	return sql, b.params
}

// RowsSQL is the query that reads the page's rows in its order: newest
// first, or, after a cursor, oldest first. cutoff, when known, is from
// CutoffSQL. Each row has row_ts, its time in Unix nanoseconds, and
// row_hash for its cursor.
func (p *Plan) RowsSQL(cutoff *int64) (string, map[string]any) {
	b := p.b.fork()
	where := p.paged
	if cutoff != nil {
		cmp := ">="
		if p.after {
			cmp = "<="
		}
		where += "\n  AND ts " + cmp + " fromUnixTimestamp64Nano(" + b.param("Int64", *cutoff) + ")"
	}
	sql := "SELECT toUnixTimestamp64Nano(ts) AS row_ts, " + p.src.hash + " AS row_hash, " + p.src.selects +
		"\nFROM " + p.src.table +
		"\nWHERE " + where +
		"\nORDER BY row_ts " + p.dir() + ", row_hash " + p.dir() +
		"\nLIMIT " + b.param("UInt32", p.want())
	return sql, b.params
}

// HistogramSQL is the query that counts every row of the range the query
// keeps, whatever the page, in steps of step from the range's start, by
// level or status class: rows of b (the step's index), g (the group) and n.
func (p *Plan) HistogramSQL(step time.Duration) (string, map[string]any) {
	b := p.b.fork()
	sql := "SELECT intDiv(toInt64(toUnixTimestamp(ts)) - " + b.param("Int64", p.from.Unix()) + ", " +
		b.param("Int64", int64(step/time.Second)) + ") AS b, " + p.src.group + " AS g, count() AS n" +
		"\nFROM " + p.src.table +
		"\nWHERE " + p.where +
		"\nGROUP BY b, g ORDER BY b, g"
	return sql, b.params
}

// Compile is the query that reads a page of q's rows from..to in scope, as
// Prepare and RowsSQL make it.
func Compile(q *Query, scope Scope, from, to time.Time, page Page) (string, map[string]any, error) {
	p, err := Prepare(q, scope, from, to, page)
	if err != nil {
		return "", nil, err
	}
	sql, params := p.RowsSQL(nil)
	return sql, params, nil
}

// CompileHistogram is the query that counts q's rows from..to in scope, as
// Prepare and HistogramSQL make it.
func CompileHistogram(q *Query, scope Scope, from, to time.Time, step time.Duration) (string, map[string]any, error) {
	p, err := Prepare(q, scope, from, to, Page{})
	if err != nil {
		return "", nil, err
	}
	sql, params := p.HistogramSQL(step)
	return sql, params, nil
}

// where is the condition that keeps q's rows from..to in scope.
func (b *builder) where(q *Query, scope Scope, from, to time.Time) (string, error) {
	s, ok := sources[q.Source]
	if !ok {
		return "", errorAt(EUnknownSource, 0, "unknown source %s. The sources are logs, build_logs and http.", q.Source)
	}
	parts := []string{
		"ts >= fromUnixTimestamp64Nano(" + b.param("Int64", from.UnixNano()) + ")",
		"ts < fromUnixTimestamp64Nano(" + b.param("Int64", to.UnixNano()) + ")",
	}
	if scope.ProjectID > 0 {
		parts = append(parts, colProject+" = "+b.param("UInt64", uint64(scope.ProjectID)))
	}
	if q.Filter != nil {
		f, err := b.expr(q.Source, scope, q.Filter)
		if err != nil {
			return "", err
		}
		parts = append(parts, "("+f+")") // an Or must not reach past the scope and range
	}
	for _, w := range q.Words {
		parts = append(parts, "positionCaseInsensitiveUTF8("+s.search+", "+b.param("String", w)+") > 0")
	}
	return strings.Join(parts, "\n  AND "), nil
}

func (b *builder) expr(src string, scope Scope, e Expr) (string, error) {
	switch e := e.(type) {
	case And:
		return b.join(src, scope, e.Terms, " AND ")
	case Or:
		return b.join(src, scope, e.Terms, " OR ")
	case Not:
		inner, err := b.expr(src, scope, e.Term)
		if err != nil {
			return "", err
		}
		return "NOT (" + inner + ")", nil
	case Cmp:
		return b.cmp(src, scope, e)
	}
	return "", fmt.Errorf("mql: unknown expression %T", e)
}

func (b *builder) join(src string, scope Scope, terms []Expr, sep string) (string, error) {
	parts := make([]string, 0, len(terms))
	for _, t := range terms {
		p, err := b.expr(src, scope, t)
		if err != nil {
			return "", err
		}
		parts = append(parts, "("+p+")")
	}
	return strings.Join(parts, sep), nil
}

// cmp is one comparison. The operator and column come from the constant
// tables; the value is always a parameter.
func (b *builder) cmp(src string, scope Scope, c Cmp) (string, error) {
	var f field
	if c.Attr {
		f = field{colAttributes, kAttr}
	} else {
		var ok bool
		if f, ok = sources[src].fields[c.Field]; !ok {
			return "", errorAt(EUnknownField, c.Pos, "%s has no field %s. Its fields are %s.", src, c.Field, fieldList(src))
		}
	}
	if !slices.Contains(takes[f.kind], c.Op) {
		return "", errorAt(EBadValue, c.Pos, "%s takes %s", c.Field, strings.Join(takes[f.kind], ", "))
	}
	v, err := convert(f, c)
	if err != nil {
		return "", err
	}
	neg := c.Op == "!=" || c.Op == "!~"
	not := func(s string) string {
		if neg {
			return "NOT " + s
		}
		return s
	}
	col := f.col
	if f.kind == kAttr {
		col = colAttributes + "[" + b.param("String", c.Field) + "]"
	}

	switch f.kind {
	case kService, kServer:
		ids, err := resolve(f.kind, scope, c)
		if err != nil {
			return "", err
		}
		return not("has(" + b.param("Array(UInt64)", ids) + ", " + col + ")"), nil
	}
	if isRegex(c.Op) {
		return not("match(" + col + ", " + b.param("String", v) + ")"), nil
	}

	switch f.kind {
	case kReplica:
		return not("startsWith(" + col + ", " + b.param("String", v) + ")"), nil
	case kLevel:
		if c.Op == "=" || c.Op == "!=" {
			break
		}
		var keep []string
		r := slices.Index(levels, c.Value)
		for i, l := range levels {
			if (c.Op == ">" && i > r) || (c.Op == ">=" && i >= r) || (c.Op == "<" && i < r) || (c.Op == "<=" && i <= r) {
				keep = append(keep, l)
			}
		}
		return "has(" + b.param("Array(String)", keep) + ", " + col + ")", nil
	case kDeployment, kDuration:
		return col + " " + sqlOps[c.Op] + " " + b.param("UInt64", v), nil
	case kStatus:
		if cl, ok := v.(statusClass); ok {
			lo, hi := uint64(cl)*100, uint64(cl+1)*100
			switch c.Op {
			case "=", "!=":
				return not("(" + col + " >= " + b.param("UInt16", lo) + " AND " + col + " < " + b.param("UInt16", hi) + ")"), nil
			case ">":
				return col + " >= " + b.param("UInt16", hi), nil
			case ">=":
				return col + " >= " + b.param("UInt16", lo), nil
			case "<":
				return col + " < " + b.param("UInt16", lo), nil
			case "<=":
				return col + " < " + b.param("UInt16", hi), nil
			}
		}
		return col + " " + sqlOps[c.Op] + " " + b.param("UInt16", v), nil
	case kAttr:
		if n, ok := v.(float64); ok {
			return "toFloat64OrNull(" + col + ") " + sqlOps[c.Op] + " " + b.param("Float64", n), nil
		}
	}
	return col + " " + sqlOps[c.Op] + " " + b.param("String", v), nil
}

// resolve is the ids a service or server value means: a name in scope (all
// that match, for a regular expression), else an id.
func resolve(k kind, scope Scope, c Cmp) ([]uint64, error) {
	names, what := scope.Services, "service"
	if k == kServer {
		names, what = scope.Servers, "server"
	}
	var ids []uint64
	add := func(list []int64) {
		for _, id := range list {
			ids = append(ids, uint64(id))
		}
	}
	if isRegex(c.Op) {
		re := regexp.MustCompile(c.Value) // checked by convert
		for name, list := range names {
			if re.MatchString(name) {
				add(list)
			}
		}
	} else if list, ok := names[c.Value]; ok {
		add(list)
	} else if id, err := strconv.ParseUint(c.Value, 10, 63); err == nil {
		ids = append(ids, id)
	} else {
		where := ""
		if k == kService && scope.ProjectID > 0 {
			where = " in this project"
		}
		return nil, errorAt(EBadValue, c.ValuePos, "there's no %s named %q%s", what, c.Value, where)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}
