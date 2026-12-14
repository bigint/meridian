package history

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/store"
)

const minuteSeries = `SELECT t, is_top, g, CAST(avg(v1) AS Nullable(Float64)) AS v FROM (
SELECT t, is_top, g, m, $outer AS v1 FROM (
SELECT {from:Int64} + intDiv(toInt64(toUnixTimestamp(ts)) - {from:Int64}, {step:Int64}) * {step:Int64} AS t,
  intDiv(toInt64(toUnixTimestamp(ts)), {sub:Int64}) AS m,
  $is_top AS is_top, if(is_top = 1, $group, '') AS g, $entity AS e, $inner
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY t, m, is_top, g, e)
GROUP BY t, is_top, g, m)
GROUP BY t, is_top, g ORDER BY t`

const requestSeries = `SELECT t, is_top, g, CAST($outer AS Nullable(Float64)) AS v FROM (
SELECT {from:Int64} + intDiv(toInt64(toUnixTimestamp(ts)) - {from:Int64}, {step:Int64}) * {step:Int64} AS t,
  $is_top AS is_top, if(is_top = 1, $group, '') AS g, $entity AS e, $inner
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY t, is_top, g, e)
GROUP BY t, is_top, g ORDER BY t`

const topMinuteGroups = `$group IN (SELECT tg FROM (
SELECT $group AS tg, intDiv(toInt64(toUnixTimestamp(ts)), {sub:Int64}) AS m, $entity AS e, $inner
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY tg, m, e)
GROUP BY tg ORDER BY max(m) DESC, sum(x) DESC, tg LIMIT 10)`

const topRequestGroups = `$group IN (SELECT $group FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY $group ORDER BY $rank DESC, $group LIMIT 10)`

const settledSQL = `SELECT min(last) AS w FROM (
SELECT server_id, max(toInt64(toUnixTimestamp(ts))) AS last FROM $table
WHERE ts >= toDateTime({since:Int64}) AND $filter
GROUP BY server_id)`

// A few of the agents' 10 s ticks, so one late batch holds the newest step back rather than
// dropping a server.
const reporting = 120

type SeriesQuery struct {
	Scope   Scope
	Metrics []string
	Range   model.HistoryRange
	By      *model.SeriesBy
}

type plan struct {
	Metric metric
	Table  string
}

func Series(ctx context.Context, ch *clickhouse.Client, st *store.Store, query SeriesQuery) (model.HistorySeries, error) {
	if len(query.Metrics) == 0 {
		return model.HistorySeries{}, paramFailed("metrics is required")
	}
	metrics := make([]metric, 0, len(query.Metrics))
	for _, name := range query.Metrics {
		metric, ok := parseMetric(name)
		if !ok {
			return model.HistorySeries{}, paramFailed("unknown metric " + strconv.Quote(name))
		}
		metrics = append(metrics, metric)
	}
	now := time.Now().Unix()
	window := newWindow(query.Range, now)
	warnings := []model.HistoryWarning{}
	var plans []plan
	seen := map[metric]bool{}
	for _, metric := range metrics {
		if seen[metric] {
			continue
		}
		seen[metric] = true
		table, warning := metric.Table(query.Scope, query.By, window.Rollup)
		if warning != nil {
			warnings = append(warnings, *warning)
			continue
		}
		plans = append(plans, plan{Metric: metric, Table: table})
	}
	tables := make([]string, 0, len(plans))
	for _, plan := range plans {
		tables = append(tables, plan.Table)
	}
	retention, err := clickhouse.SavedRetention(ctx, st)
	if err != nil {
		return model.HistorySeries{}, storeFailed(err)
	}
	from, shortened := Shorten(tables, window.From, now, window.Step, retention)
	warnings = append(warnings, shortened...)
	window.From = from

	names := NewLabeler(st)
	series := []model.HistoryLine{}
	for _, plan := range plans {
		read := read{Scope: query.Scope, Metric: plan.Metric, Table: plan.Table, By: query.By}
		lines, err := read.Lines(ctx, ch, names, window, now)
		if err != nil {
			return model.HistorySeries{}, err
		}
		series = append(series, lines...)
	}
	deploys, err := deploys(ctx, st, query.Scope, window.From, window.To)
	if err != nil {
		return model.HistorySeries{}, storeFailed(err)
	}
	return model.HistorySeries{
		From:     window.From,
		To:       window.To,
		Step:     window.Step,
		Series:   series,
		Deploys:  deploys,
		Warnings: warnings,
	}, nil
}

type cell struct {
	T     int64    `json:"t"`
	IsTop uint8    `json:"is_top"`
	G     string   `json:"g"`
	V     *float64 `json:"v"`
}

type read struct {
	Scope  Scope
	Metric metric
	Table  string
	By     *model.SeriesBy
}

// key is a line: whether its group is in the top ten, and the group.
type key struct {
	Top   bool
	Group string
}

func (r read) Lines(ctx context.Context, ch *clickhouse.Client, names *Labeler, window window, now int64) ([]model.HistoryLine, error) {
	cells, err := r.Cells(ctx, ch, window)
	if err != nil {
		return nil, err
	}
	values := map[key]map[int64]*float64{}
	totals := map[key]float64{}
	for _, cell := range cells {
		key := key{Top: cell.IsTop == 1, Group: cell.G}
		v := cell.V
		if r.Metric.Rate() && v != nil {
			partial := partial(*v, cell.T, now, window.Step)
			v = &partial
		}
		if v != nil {
			totals[key] += *v
		}
		if values[key] == nil {
			values[key] = map[int64]*float64{}
		}
		values[key][cell.T] = v
	}
	if r.By == nil && len(values) == 0 {
		values[key{Top: true}] = map[int64]*float64{}
	}
	keys := make([]key, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b key) int {
		if a.Top != b.Top {
			if a.Top {
				return -1
			}
			return 1
		}
		// Larger totals first; NaN ranks as equal.
		ta, tb := totals[a], totals[b]
		if ta > tb {
			return -1
		}
		if ta < tb {
			return 1
		}
		return cmp.Compare(a.Group, b.Group)
	})
	name := r.Metric.Name()
	lines := make([]model.HistoryLine, 0, len(keys))
	for _, key := range keys {
		line := model.HistoryLine{
			Key:    name,
			Metric: name,
			Group:  nil,
			Label:  r.Metric.Label(),
			Points: fill(values[key], window, r.Metric.Counter()),
		}
		if r.By != nil {
			group := other
			if key.Top {
				group = key.Group
			}
			line.Key = name + ":" + group
			label, err := names.Label(ctx, byName(*r.By), group)
			if err != nil {
				return nil, storeFailed(err)
			}
			line.Label = label
			if group != "" {
				line.Group = &group
			}
		}
		lines = append(lines, line)
	}
	return lines, nil
}

func (r read) Cells(ctx context.Context, ch *clickhouse.Client, window window) ([]cell, error) {
	agg := r.Metric.Agg(r.Table)
	family := familyOf(r.Table)
	filter := r.Scope.Filter()
	groupExpr, grouped := "", false
	if r.By != nil {
		groupExpr, grouped = group(r.Table, *r.By)
	}
	entity := family.Entity()
	template := minuteSeries
	topTemplate := topMinuteGroups
	if family == familyHTTP {
		template = requestSeries
		topTemplate = topRequestGroups
	}
	shared := map[string]string{
		"table":  r.Table,
		"filter": filter,
		"entity": entity,
		"inner":  agg.Inner,
		"rank":   agg.Rank,
	}
	isTop := "1"
	group := "''"
	if grouped {
		top := maps.Clone(shared)
		top["group"] = groupExpr
		isTop = fillIn(topTemplate, top)
		group = groupExpr
	}
	values := maps.Clone(shared)
	values["outer"] = agg.Outer
	values["is_top"] = isTop
	values["group"] = group
	sql := fillIn(template, values)
	to := window.To
	now := time.Now().Unix()
	if family != familyHTTP && to > now-reporting {
		cut, err := r.settled(ctx, ch, window.Step, now)
		if err != nil {
			return nil, err
		}
		if cut > 0 {
			to = min(to, cut)
		}
	}
	params := clickhouse.Params{
		"from": window.From,
		"to":   to,
		"step": window.Step,
		"sub":  subStep(r.Table, window.Step),
	}
	r.Scope.Bind(params)
	var cells []cell
	if err := ch.Query(ctx, sql, params, &cells); err != nil {
		return nil, clickHouseFailed(err)
	}
	return cells, nil
}

// settled is where the steps every server has reported end, or 0 when none has: values sum over
// servers, so a step still waiting for some is left out rather than drawn as a dip.
func (r read) settled(ctx context.Context, ch *clickhouse.Client, step int64, now int64) (int64, error) {
	type newest struct {
		W int64 `json:"w"`
	}
	raw := clickhouse.TableContainerMetrics
	if r.Table == clickhouse.TableHostMetrics || r.Table == clickhouse.TableHostMetrics1m {
		raw = clickhouse.TableHostMetrics
	}
	sql := fillIn(settledSQL, map[string]string{"table": raw, "filter": r.Scope.Filter()})
	params := clickhouse.Params{"since": now - reporting}
	r.Scope.Bind(params)
	var rows []newest
	if err := ch.Query(ctx, sql, params, &rows); err != nil {
		return 0, clickHouseFailed(err)
	}
	if len(rows) == 0 || rows[0].W <= 0 {
		return 0, nil
	}
	sub := subStep(r.Table, step)
	return (rows[0].W/sub + 1) * sub, nil
}

func subStep(table string, step int64) int64 {
	if table == clickhouse.TableHostMetrics1m || table == clickhouse.TableContainerMetrics1m {
		return 60
	}
	return min(step, 60)
}

// partial scales the last, partial step's count up to a whole step.
func partial(v float64, t int64, now int64, step int64) float64 {
	ran := now - t
	if ran < step {
		return v * float64(step) / float64(max(ran, 1))
	}
	return v
}

func fill(values map[int64]*float64, window window, counter bool) []model.HistoryPoint {
	step := max(window.Step, 1)
	points := []model.HistoryPoint{}
	for t := window.From; t < window.To; t += step {
		v := values[t]
		if counter && v == nil {
			zero := 0.0
			v = &zero
		}
		points = append(points, model.HistoryPoint{T: t, V: v})
	}
	return points
}
