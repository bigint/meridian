package history

import (
	"context"
	"slices"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/store"
)

// A shortened range starts on a whole 30th of it.
const steps = 30

type tileMetric struct {
	Key    model.TileKey
	Metric metric
}

var tiles = [6]tileMetric{
	{model.TileKeyRequests, metricRequestsCount},
	{model.TileKeyErrorRate, metricErrorRate},
	{model.TileKeyP95, metricP95},
	{model.TileKeyCPU, metricCPU},
	{model.TileKeyMemory, metricMemory},
	{model.TileKeyEgress, metricEgress},
}

func unit(key model.TileKey) model.HistoryUnit {
	switch key {
	case model.TileKeyRequests:
		return model.UnitCount
	case model.TileKeyErrorRate:
		return model.UnitPercent
	case model.TileKeyP95:
		return model.UnitMilliseconds
	case model.TileKeyCPU:
		return model.UnitCores
	default:
		return model.UnitBytes
	}
}

type tileRead struct {
	Tile     model.HistoryTile
	Warnings []model.HistoryWarning
}

// Summary is the headline tiles over a range, each with the range before.
func Summary(ctx context.Context, ch *clickhouse.Client, st *store.Store, scope Scope, r model.HistoryRange) (model.HistorySummary, error) {
	now := time.Now().Unix()
	window := newWindow(r, now)
	retention, err := clickhouse.SavedRetention(ctx, st)
	if err != nil {
		return model.HistorySummary{}, storeFailed(err)
	}
	done := make([]tileRead, len(tiles))
	group, groupCtx := errgroup.WithContext(ctx)
	for i, t := range tiles {
		// Every tile's metric has a rollup for every scope ungrouped; a tile is one figure, so
		// minutes are fine enough.
		table, _ := t.Metric.Table(scope, nil, true)
		r := read{Scope: scope, Metric: t.Metric, Table: table}
		group.Go(func() error {
			read, err := tile(groupCtx, ch, t.Key, r, window, now, retention)
			done[i] = read
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return model.HistorySummary{}, err
	}
	shown := make([]model.HistoryTile, 0, len(done))
	warnings := []model.HistoryWarning{}
	for _, read := range done {
		shown = append(shown, read.Tile)
		for _, warning := range read.Warnings {
			// Every warning here is a shortened range, which its message names whole.
			same := func(w model.HistoryWarning) bool { return w.Message == warning.Message }
			if !slices.ContainsFunc(warnings, same) {
				warnings = append(warnings, warning)
			}
		}
	}
	return model.HistorySummary{Tiles: shown, Warnings: warnings}, nil
}

func tile(ctx context.Context, ch *clickhouse.Client, key model.TileKey, read read, window window, now int64, retention clickhouse.Retention) (tileRead, error) {
	span := window.To - window.From
	start, shortened := Shorten([]string{read.Table}, window.From, now, span/steps, retention)
	value, err := single(ctx, ch, read, start, window.To, true)
	if err != nil {
		return tileRead{}, err
	}
	// Only when the table keeps all of it: a part would show a false change.
	kept := now - clickhouse.KeptDays(read.Table, retention)*86_400
	var previous *float64
	if window.From-span >= kept {
		previous, err = single(ctx, ch, read, window.From-span, window.From, false)
		if err != nil {
			return tileRead{}, err
		}
	}
	tile := model.HistoryTile{
		Key:      key,
		Value:    value,
		Previous: previous,
		Unit:     unit(key),
	}
	return tileRead{Tile: tile, Warnings: shortened}, nil
}

// single is one figure over a range. With no rows, a counter is 0 only when zero says so:
// a range before with nothing kept has no figure.
func single(ctx context.Context, ch *clickhouse.Client, read read, from int64, to int64, zero bool) (*float64, error) {
	if from >= to {
		return nil, nil
	}
	from, to = wholeMinutes(from, to)
	window := window{From: from, To: to, Step: to - from}
	cells, err := read.Cells(ctx, ch, window)
	if err != nil {
		return nil, err
	}
	if len(cells) > 0 {
		return cells[0].V, nil
	}
	if zero && read.Metric.Counter() {
		value := 0.0
		return &value, nil
	}
	return nil, nil
}
