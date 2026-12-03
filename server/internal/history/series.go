package history

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/store"
)

// The table families: one row per host, per container, or per request.
type fam int

const (
	famHost fam = iota
	famContainer
	famHTTP
)

func family(table string) fam {
	switch table {
	case clickhouse.TableHostMetrics, clickhouse.TableHostMetrics1m:
		return famHost
	case clickhouse.TableContainerMetrics, clickhouse.TableContainerMetrics1m:
		return famContainer
	}
	return famHTTP
}

// entity is what a family's rows are about. For hosts and containers a
// value is averaged over each entity in a minute, the entities are summed
// per minute, and the sums are averaged over the step: a fleet's CPU is its
// hosts' CPU added up, and a replica that lived for part of a step counts
// only for the minutes it lived.
var entity = map[fam]string{
	famHost:      "server_id",
	famContainer: "concat(toString(server_id), '/', replica)",
	famHTTP:      "0",
}

// groups is, per table, the expression each by groups on.
var groups = map[string]map[string]string{
	clickhouse.TableHostMetrics:   {"server": "toString(server_id)"},
	clickhouse.TableHostMetrics1m: {"server": "toString(server_id)"},
	clickhouse.TableContainerMetrics: {
		"service": "toString(service_id)", "server": "toString(server_id)",
		"replica": "concat(toString(server_id), '/', replica)",
	},
	clickhouse.TableContainerMetrics1m: {
		"service": "toString(service_id)", "server": "toString(server_id)",
		"replica": "concat(toString(server_id), '/', replica)",
	},
	clickhouse.TableHTTP: {
		"service": "toString(service_id)", "server": "toString(server_id)",
		"replica":      "concat(toString(server_id), '/', replica)",
		"status_class": "concat(toString(intDiv(status, 100)), 'xx')",
		"country":      "country", "path": "path",
	},
	clickhouse.TableHTTP1m: {"service": "toString(service_id)", "server": "toString(server_id)"},
}

// agg is how a metric is read from one table: inner aggregates one entity's
// rows in a minute (requests: in a step) into x (and y), and outer combines
// the entities. For requests, rank orders the groups for the top 10; host
// and container groups are ranked by their total, the sum of x.
type agg struct{ inner, outer, rank string }

// metric is a metric's name, label and unit, and how each table keeps it.
type metric struct {
	label, unit string
	counter     bool // a step with no rows is 0, not missing
	rate        bool // per minute: the last, partial step is over the time it has run
	hostOnly    bool // kept only per host
	aggs        map[string]agg
}

// Units.
const (
	unitCores   = "cores"
	unitPercent = "percent"
	unitBytes   = "bytes"
	unitRate    = "bytes/s"
	unitLoad    = "load"
	unitPerMin  = "req/min"
	unitMS      = "ms"
	unitCount   = "count"
)

func avgOf(col string) map[string]agg {
	return map[string]agg{
		clickhouse.TableHostMetrics:   {"avg(" + col + ") AS x", "sum(x)", ""},
		clickhouse.TableHostMetrics1m: {"avgMerge(" + col + "_avg) AS x", "sum(x)", ""},
	}
}

func containerAvg(col string, m map[string]agg) map[string]agg {
	if m == nil {
		m = map[string]agg{}
	}
	m[clickhouse.TableContainerMetrics] = agg{"avg(" + col + ") AS x", "sum(x)", ""}
	m[clickhouse.TableContainerMetrics1m] = agg{"avgMerge(" + col + "_avg) AS x", "sum(x)", ""}
	return m
}

func httpAgg(raw, rollup, rankRaw, rankRollup string) map[string]agg {
	return map[string]agg{
		clickhouse.TableHTTP:   {raw + " AS x", "any(x)", rankRaw},
		clickhouse.TableHTTP1m: {rollup + " AS x", "any(x)", rankRollup},
	}
}

// requestsCount is the number of requests, for the summary's tile.
const requestsCount = "requests_count"

var metrics = map[string]metric{
	"cpu":    {label: "CPU", unit: unitCores, aggs: containerAvg("cpu_cores", avgOf("cpu_cores"))},
	"memory": {label: "Memory", unit: unitBytes, aggs: containerAvg("mem_used", avgOf("mem_used"))},
	"cpu_percent": {label: "CPU", unit: unitPercent, hostOnly: true, aggs: map[string]agg{
		clickhouse.TableHostMetrics:   {"avg(cpu_cores) AS x, max(cores) AS y", "sum(x) * 100 / nullIf(sum(y), 0)", ""},
		clickhouse.TableHostMetrics1m: {"avgMerge(cpu_cores_avg) AS x, maxMerge(cores) AS y", "sum(x) * 100 / nullIf(sum(y), 0)", ""},
	}},
	"memory_percent": {label: "Memory", unit: unitPercent, hostOnly: true, aggs: map[string]agg{
		clickhouse.TableHostMetrics:   {"avg(mem_used) AS x, max(mem_total) AS y", "sum(x) * 100 / nullIf(sum(y), 0)", ""},
		clickhouse.TableHostMetrics1m: {"avgMerge(mem_used_avg) AS x, maxMerge(mem_total) AS y", "sum(x) * 100 / nullIf(sum(y), 0)", ""},
	}},
	"network_rx": {label: "Network in", unit: unitRate, aggs: containerAvg("net_rx", avgOf("net_rx"))},
	"network_tx": {label: "Network out", unit: unitRate, aggs: containerAvg("net_tx", avgOf("net_tx"))},
	"disk_read":  {label: "Disk read", unit: unitRate, aggs: containerAvg("disk_read", nil)},
	"disk_write": {label: "Disk write", unit: unitRate, aggs: containerAvg("disk_write", nil)},
	"load1":      {label: "Load", unit: unitLoad, hostOnly: true, aggs: avgOf("load1")},
	"disk_used": {label: "Disk used", unit: unitBytes, hostOnly: true, aggs: map[string]agg{
		clickhouse.TableHostMetrics:   {"max(disk_used) AS x", "sum(x)", ""},
		clickhouse.TableHostMetrics1m: {"maxMerge(disk_used_max) AS x", "sum(x)", ""},
	}},
	"requests": {label: "Requests", unit: unitPerMin, counter: true, rate: true, aggs: httpAgg(
		"count() * 60 / {step:Int64}", "sum(requests) * 60 / {step:Int64}", "count()", "sum(requests)")},
	"errors_4xx": {label: "4xx", unit: unitPerMin, counter: true, rate: true, aggs: httpAgg(
		"countIf(status >= 400 AND status < 500) * 60 / {step:Int64}", "sum(errors_4xx) * 60 / {step:Int64}",
		"countIf(status >= 400 AND status < 500)", "sum(errors_4xx)")},
	"errors_5xx": {label: "5xx", unit: unitPerMin, counter: true, rate: true, aggs: httpAgg(
		"countIf(status >= 500) * 60 / {step:Int64}", "sum(errors_5xx) * 60 / {step:Int64}",
		"countIf(status >= 500)", "sum(errors_5xx)")},
	"error_rate": {label: "Error rate", unit: unitPercent, aggs: httpAgg(
		"countIf(status >= 500) * 100 / count()", "if(sum(requests) = 0, NULL, sum(errors_5xx) * 100 / sum(requests))",
		"countIf(status >= 500)", "sum(errors_5xx)")},
	"p50": {label: "p50", unit: unitMS, aggs: httpAgg(
		"quantile(0.5)(duration_us) / 1000", "quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[1] / 1000", "count()", "sum(requests)")},
	"p95": {label: "p95", unit: unitMS, aggs: httpAgg(
		"quantile(0.95)(duration_us) / 1000", "quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[2] / 1000", "count()", "sum(requests)")},
	"p99": {label: "p99", unit: unitMS, aggs: httpAgg(
		"quantile(0.99)(duration_us) / 1000", "quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[3] / 1000", "count()", "sum(requests)")},
	"egress": {label: "Egress", unit: unitBytes, counter: true, aggs: httpAgg(
		"sum(tx_bytes)", "sum(tx_bytes)", "sum(tx_bytes)", "sum(tx_bytes)")},
	requestsCount: {label: "Requests", unit: unitCount, counter: true, aggs: httpAgg(
		"count()", "sum(requests)", "count()", "sum(requests)")},
}

// minuteSeriesSQL reads one host or container metric in steps: each
// entity's aggregate in a minute (or the step, when shorter), the entities
// combined per minute, then the minutes averaged over the step. Its blanks
// are the outer aggregate, the top-10 test, the group, the entity, the
// inner aggregates, the table and the scope filter.
const minuteSeriesSQL = `SELECT t, is_top, g, avg(v1) AS v FROM (
SELECT t, is_top, g, m, %s AS v1 FROM (
SELECT {from:Int64} + intDiv(toInt64(toUnixTimestamp(ts)) - {from:Int64}, {step:Int64}) * {step:Int64} AS t,
  intDiv(toInt64(toUnixTimestamp(ts)), {sub:Int64}) AS m,
  %s AS is_top, if(is_top = 1, %s, '') AS g, %s AS e, %s
FROM %s
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND %s
GROUP BY t, m, is_top, g, e)
GROUP BY t, is_top, g, m)
GROUP BY t, is_top, g ORDER BY t`

// requestSeriesSQL reads one request metric in steps, straight from the
// requests (or their minutes) in each step. Its blanks are the outer
// aggregate, the top-10 test, the group, the entity, the inner aggregates,
// the table and the scope filter.
const requestSeriesSQL = `SELECT t, is_top, g, %s AS v FROM (
SELECT {from:Int64} + intDiv(toInt64(toUnixTimestamp(ts)) - {from:Int64}, {step:Int64}) * {step:Int64} AS t,
  %s AS is_top, if(is_top = 1, %s, '') AS g, %s AS e, %s
FROM %s
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND %s
GROUP BY t, is_top, g, e)
GROUP BY t, is_top, g ORDER BY t`

// topMinuteGroupsSQL is true for the 10 host or container groups with the
// highest total over the range: the sum of each entity's minutes. Its blanks
// are the group, the group, the entity, the inner aggregates, the table and
// the scope filter.
const topMinuteGroupsSQL = `%s IN (SELECT tg FROM (
SELECT %s AS tg, intDiv(toInt64(toUnixTimestamp(ts)), {sub:Int64}) AS m, %s AS e, %s
FROM %s
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND %s
GROUP BY tg, m, e)
GROUP BY tg ORDER BY sum(x) DESC LIMIT 10)`

// topRequestGroupsSQL is true for the 10 request groups ranked first over
// the range. Its blanks are the group, the group, the table, the scope
// filter, the group and the rank.
const topRequestGroupsSQL = `%s IN (SELECT %s FROM %s
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND %s
GROUP BY %s ORDER BY %s DESC LIMIT 10)`

// pick is the table a metric is read from for a scope and grouping, or why
// it can't be.
func pick(name, scope, by string, rollup bool) (string, string) {
	m := metrics[name]
	perHost := scope == ScopeFleet || scope == ScopeServer
	byHost := by == "" || by == "server"
	if _, ok := m.aggs[clickhouse.TableHTTP]; ok {
		if rollup && (by == "" || by == "service" || by == "server") {
			return clickhouse.TableHTTP1m, ""
		}
		return clickhouse.TableHTTP, ""
	}
	if _, ok := m.aggs[clickhouse.TableHostMetrics]; ok && perHost && byHost {
		if rollup {
			return clickhouse.TableHostMetrics1m, ""
		}
		return clickhouse.TableHostMetrics, ""
	}
	if m.hostOnly {
		if !perHost {
			return "", fmt.Sprintf("W_METRIC_UNAVAILABLE: %s is kept per server, not per %s", name, scope)
		}
		return "", fmt.Sprintf("W_METRIC_UNAVAILABLE: %s can't be split by %s", name, by)
	}
	if _, ok := groups[clickhouse.TableContainerMetrics][by]; by != "" && !ok {
		return "", fmt.Sprintf("W_METRIC_UNAVAILABLE: %s can't be split by %s", name, by)
	}
	if rollup {
		return clickhouse.TableContainerMetrics1m, ""
	}
	return clickhouse.TableContainerMetrics, ""
}

// SeriesQuery asks for metrics of a scope over a range, optionally split by
// a grouping.
type SeriesQuery struct {
	Scope   string
	ID      int64
	Metrics []string
	Range   string
	By      string
}

// Point is a step's start in Unix seconds and its value; V is nil where
// nothing was kept.
type Point struct {
	T int64
	V *float64
}

// Line is one metric, or one group of it.
type Line struct {
	Key, Metric, Group, Label, Unit string // Group is empty without by
	Points                          []Point
}

// SeriesResult is the lines, the deploys in the range and what couldn't be
// done as asked.
type SeriesResult struct {
	From, To time.Time
	Step     time.Duration
	Series   []Line
	Deploys  []Deploy
	Warnings []string
}

// bys are the groupings a series can be split by.
var bys = map[string]bool{"service": true, "server": true, "replica": true, "status_class": true, "country": true, "path": true}

// Series reads q's metrics.
func Series(ctx context.Context, ch *clickhouse.Client, st *store.Store, q SeriesQuery) (SeriesResult, error) {
	if err := checkScope(q.Scope, q.ID); err != nil {
		return SeriesResult{}, err
	}
	if q.Range == "" {
		q.Range = DefaultRange
	}
	if !ValidRange(q.Range) {
		return SeriesResult{}, paramError("range must be 1h, 6h, 24h, 7d or 30d")
	}
	if q.By != "" && !bys[q.By] {
		return SeriesResult{}, paramError("by must be service, server, replica, status_class, country or path")
	}
	if len(q.Metrics) == 0 {
		return SeriesResult{}, paramError("metrics is required")
	}
	for _, m := range q.Metrics {
		if _, ok := metrics[m]; !ok || m == requestsCount {
			return SeriesResult{}, paramError("unknown metric %q", m)
		}
	}
	now := time.Now().UTC()
	from, to, step, rollup := Window(q.Range, now)
	out := SeriesResult{To: to, Step: step, Series: []Line{}, Warnings: []string{}}
	type plan struct{ metric, table string }
	var plans []plan
	var tables []string
	seen := map[string]bool{}
	for _, m := range q.Metrics {
		if seen[m] {
			continue
		}
		seen[m] = true
		table, warn := pick(m, q.Scope, q.By, rollup)
		if warn != "" {
			out.Warnings = append(out.Warnings, warn)
			continue
		}
		if _, ok := scopeFilter(q.Scope, table); !ok {
			out.Warnings = append(out.Warnings, fmt.Sprintf("W_METRIC_UNAVAILABLE: %s is kept per server, not per %s", m, q.Scope))
			continue
		}
		plans = append(plans, plan{m, table})
		tables = append(tables, table)
	}
	r, err := Retention(ctx, st)
	if err != nil {
		return SeriesResult{}, err
	}
	from, warnings := Shorten(tables, from, now, step, r)
	out.From = from
	out.Warnings = append(out.Warnings, warnings...)

	names := NewLabeler(st)
	for _, p := range plans {
		lines, err := readLines(ctx, ch, names, q.Scope, q.ID, p.metric, p.table, q.By, from, to, now, step)
		if err != nil {
			return SeriesResult{}, err
		}
		out.Series = append(out.Series, lines...)
	}
	if out.Deploys, err = deploys(ctx, st, q.Scope, q.ID, from, to); err != nil {
		return SeriesResult{}, err
	}
	return out, nil
}

// cell is one row of the series SQL.
type cell struct {
	T     int64    `json:"t"`
	IsTop uint8    `json:"is_top"`
	G     string   `json:"g"`
	V     *float64 `json:"v"`
}

// query runs the series SQL for one metric and table. Host and container
// rows stop where settled says.
func query(ctx context.Context, ch *clickhouse.Client, scope string, id int64, name, table, by string, from, to time.Time, step time.Duration) ([]cell, error) {
	a := metrics[name].aggs[table]
	filter, _ := scopeFilter(scope, table)
	ent := entity[family(table)]
	isTop, group := "1", "''"
	var sql string
	if family(table) == famHTTP {
		if by != "" {
			group = groups[table][by]
			isTop = fmt.Sprintf(topRequestGroupsSQL, group, group, table, filter, group, a.rank)
		}
		sql = fmt.Sprintf(requestSeriesSQL, a.outer, isTop, group, ent, a.inner, table, filter)
	} else {
		if by != "" {
			group = groups[table][by]
			isTop = fmt.Sprintf(topMinuteGroupsSQL, group, group, ent, a.inner, table, filter)
		}
		sql = fmt.Sprintf(minuteSeriesSQL, a.outer, isTop, group, ent, a.inner, table, filter)
	}
	if family(table) != famHTTP && to.After(time.Now().Add(-reporting)) {
		cut, err := settled(ctx, ch, scope, id, table, step)
		if err != nil {
			return nil, err
		}
		if !cut.IsZero() && cut.Before(to) {
			to = cut
		}
	}
	params := map[string]any{"from": from.Unix(), "to": to.Unix(), "step": int64(step / time.Second), "sub": subStep(table, step)}
	if scope != ScopeFleet {
		params["id"] = id
	}
	var cells []cell
	if err := ch.Query(ctx, sql, params, &cells); err != nil {
		return nil, err
	}
	return cells, nil
}

// reporting is how recently a server must have sent host or container rows
// to count as reporting: a few of the agents' 10 s ticks, so one late batch
// holds the newest step back rather than dropping the server from it.
const reporting = 2 * time.Minute

// settledSQL is, of the servers that sent rows in the last minutes, the
// oldest newest row: every reporting server has sent its rows up to then.
// Its blanks are the raw table and the scope filter.
const settledSQL = `SELECT min(last) AS w FROM (
SELECT server_id, max(toInt64(toUnixTimestamp(ts))) AS last FROM %s
WHERE ts >= toDateTime({since:Int64}) AND %s
GROUP BY server_id)`

// rawOf is the raw table a host or container table's minutes are made from.
var rawOf = map[string]string{
	clickhouse.TableHostMetrics:        clickhouse.TableHostMetrics,
	clickhouse.TableHostMetrics1m:      clickhouse.TableHostMetrics,
	clickhouse.TableContainerMetrics:   clickhouse.TableContainerMetrics,
	clickhouse.TableContainerMetrics1m: clickhouse.TableContainerMetrics,
}

// settled is where a host or container series stops: the end of the
// newest sub-step every reporting server has sent rows in. Host and
// container values are summed over the servers, so a sub-step still
// waiting for some of them would read low (and a fleet's memory total would
// count only the servers in it); it and every step after it are left out,
// missing, rather than drawn as a dip. Zero when no server reported lately,
// or the range ends before it matters.
func settled(ctx context.Context, ch *clickhouse.Client, scope string, id int64, table string, step time.Duration) (time.Time, error) {
	now := time.Now().UTC()
	filter, _ := scopeFilter(scope, table)
	params := map[string]any{"since": now.Add(-reporting).Unix()}
	if scope != ScopeFleet {
		params["id"] = id
	}
	var rows []struct {
		W int64 `json:"w"`
	}
	if err := ch.Query(ctx, fmt.Sprintf(settledSQL, rawOf[table], filter), params, &rows); err != nil {
		return time.Time{}, err
	}
	if len(rows) == 0 || rows[0].W <= 0 {
		return time.Time{}, nil
	}
	sub := subStep(table, step)
	return time.Unix((rows[0].W/sub+1)*sub, 0).UTC(), nil
}

// subStep is the seconds host and container values are combined over before
// they are averaged over a step: a minute, or the step when it is shorter.
// The _1m tables hold minutes already.
func subStep(table string, step time.Duration) int64 {
	if table == clickhouse.TableHostMetrics1m || table == clickhouse.TableContainerMetrics1m {
		return 60
	}
	return int64(min(step, time.Minute) / time.Second)
}

// other is the group of every group past the top 10.
const other = "other"

// readLines is one metric's lines: one without by, else one a group, the
// busiest first and the rest as "other" last. Every step of the range has a
// point.
//
// A rate's last step, still running at now, is over the time it has run.
func readLines(ctx context.Context, ch *clickhouse.Client, names *Labeler, scope string, id int64, name, table, by string, from, to, now time.Time, step time.Duration) ([]Line, error) {
	cells, err := query(ctx, ch, scope, id, name, table, by, from, to, step)
	if err != nil {
		return nil, err
	}
	m := metrics[name]
	type key struct {
		top bool
		g   string
	}
	values := map[key]map[int64]*float64{}
	totals := map[key]float64{}
	for _, c := range cells {
		k := key{c.IsTop == 1, c.G}
		if values[k] == nil {
			values[k] = map[int64]*float64{}
		}
		if m.rate && c.V != nil {
			c.V = partial(*c.V, c.T, now, step)
		}
		values[k][c.T] = c.V
		if c.V != nil {
			totals[k] += *c.V
		}
	}
	if by == "" && len(values) == 0 {
		values[key{true, ""}] = map[int64]*float64{}
	}
	keys := make([]key, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b key) int {
		if a.top != b.top {
			if a.top {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(totals[b], totals[a]), cmp.Compare(a.g, b.g))
	})
	var lines []Line
	for _, k := range keys {
		l := Line{Key: name, Metric: name, Label: m.label, Unit: m.unit}
		if by != "" {
			l.Group = k.g
			if !k.top {
				l.Group = other
			}
			l.Key = name + ":" + l.Group
			l.Label, err = names.Label(ctx, by, l.Group)
			if err != nil {
				return nil, err
			}
		}
		l.Points = fill(values[k], from, to, step, m.counter)
		lines = append(lines, l)
	}
	return lines, nil
}

// partial is a per-minute rate of the step starting at t, over the time the
// step has run when it is still running at now (at least a second).
func partial(v float64, t int64, now time.Time, step time.Duration) *float64 {
	stepS := float64(step / time.Second)
	if ran := float64(now.Unix() - t); ran < stepS {
		v = v * stepS / max(ran, 1)
	}
	return &v
}

// fill is a point for every step from from to to, zero or missing where
// nothing was read.
func fill(values map[int64]*float64, from, to time.Time, step time.Duration, counter bool) []Point {
	out := make([]Point, 0, int(to.Sub(from)/step))
	zero := 0.0
	for t := from.Unix(); t < to.Unix(); t += int64(step / time.Second) {
		v := values[t]
		if v == nil && counter {
			v = &zero
		}
		out = append(out, Point{T: t, V: v})
	}
	return out
}
