package history

import (
	"context"
	"time"

	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/store"
)

// sparkPoints is how many points a tile's sparkline has.
const sparkPoints = 30

// tiles are the summary's tiles, in order, and the metric each reads.
var tiles = []struct{ key, metric string }{
	{"requests", requestsCount},
	{"error_rate", "error_rate"},
	{"p95", "p95"},
	{"cpu", "cpu"},
	{"memory", "memory"},
	{"egress", "egress"},
}

// SummaryQuery asks for a scope's tiles over a range.
type SummaryQuery struct {
	Scope string
	ID    int64
	Range string
}

// Tile is one figure over the range, the same over the range before (nil
// when retention no longer keeps all of it), and a sparkline. requests and
// egress are totals; error_rate, p95, cpu and memory are over the whole
// range.
type Tile struct {
	Key, Unit       string
	Value, Previous *float64
	Spark           []Point
}

// SummaryResult is the tiles.
type SummaryResult struct {
	From, To time.Time
	Tiles    []Tile
	Warnings []string
}

// Summary reads q's tiles.
func Summary(ctx context.Context, ch *clickhouse.Client, st *store.Store, q SummaryQuery) (SummaryResult, error) {
	if err := checkScope(q.Scope, q.ID); err != nil {
		return SummaryResult{}, err
	}
	if q.Range == "" {
		q.Range = DefaultRange
	}
	if !ValidRange(q.Range) {
		return SummaryResult{}, paramError("range must be 1h, 6h, 24h, 7d or 30d")
	}
	now := time.Now().UTC()
	from, to, _, rollup := Window(q.Range, now)
	span := to.Sub(from)
	spark := span / sparkPoints
	r, err := Retention(ctx, st)
	if err != nil {
		return SummaryResult{}, err
	}
	out := SummaryResult{From: from, To: to, Tiles: []Tile{}, Warnings: []string{}}
	names := NewLabeler(st)
	for _, t := range tiles {
		m := metrics[t.metric]
		table, _ := pick(t.metric, q.Scope, "", rollup)
		tile := Tile{Key: t.key, Unit: m.unit}
		start, warnings := Shorten([]string{table}, from, now, spark, r)
		for _, w := range warnings {
			if !contains(out.Warnings, w) {
				out.Warnings = append(out.Warnings, w)
			}
		}
		if tile.Value, err = single(ctx, ch, q.Scope, q.ID, t.metric, table, start, to, true); err != nil {
			return SummaryResult{}, err
		}
		// The range before only when the table still keeps all of it: a
		// part of it would make a false change.
		kept := now.Add(-time.Duration(KeptDays(table, r)) * 24 * time.Hour)
		if !from.Add(-span).Before(kept) {
			if tile.Previous, err = single(ctx, ch, q.Scope, q.ID, t.metric, table, from.Add(-span), from, false); err != nil {
				return SummaryResult{}, err
			}
		}
		lines, err := readLines(ctx, ch, names, q.Scope, q.ID, t.metric, table, "", from, to, now, spark)
		if err != nil {
			return SummaryResult{}, err
		}
		tile.Spark = lines[0].Points
		out.Tiles = append(out.Tiles, tile)
	}
	return out, nil
}

// single is a metric over [from, to) as one figure. Host and container
// values are averaged over the minutes, so a replica replaced in the range
// counts once. With no rows at all a counter is 0 when zero says so, else
// nil: the range before, with nothing kept, has no figure to compare with.
func single(ctx context.Context, ch *clickhouse.Client, scope string, id int64, name, table string, from, to time.Time, zero bool) (*float64, error) {
	if !from.Before(to) {
		return nil, nil
	}
	cells, err := query(ctx, ch, scope, id, name, table, "", from, to, to.Sub(from))
	if err != nil {
		return nil, err
	}
	if len(cells) == 0 {
		if zero && metrics[name].counter {
			v := 0.0
			return &v, nil
		}
		return nil, nil
	}
	return cells[0].V, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
