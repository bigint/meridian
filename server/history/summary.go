package history

import (
	"context"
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
	var reads []read
	var keys []model.TileKey
	for _, tile := range tiles {
		// Every tile's metric has a rollup for every scope ungrouped; a tile is one figure, so
		// minutes are fine enough.
		table, warning := tile.Metric.Table(scope, nil, true)
		if warning != nil {
			continue
		}
		reads = append(reads, read{Scope: scope, Metric: tile.Metric, Table: table, By: nil})
		keys = append(keys, tile.Key)
	}
	done := make([]tileRead, len(reads))
	group, groupCtx := errgroup.WithContext(ctx)
	for i := range reads {
		group.Go(func() error {
			read, err := tile(groupCtx, ch, keys[i], reads[i], window, now, retention)
			done[i] = read
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return model.HistorySummary{}, err
	}
	tiles := make([]model.HistoryTile, 0, len(tiles))
	warnings := []model.HistoryWarning{}
	for _, read := range done {
		tiles = append(tiles, read.Tile)
		for _, warning := range read.Warnings {
			if !hasWarning(warnings, warning) {
				warnings = append(warnings, warning)
			}
		}
	}
	return model.HistorySummary{Tiles: tiles, Warnings: warnings}, nil
}

func hasWarning(warnings []model.HistoryWarning, warning model.HistoryWarning) bool {
	for _, w := range warnings {
		if sameWarning(w, warning) {
			return true
		}
	}
	return false
}

func sameWarning(a, b model.HistoryWarning) bool {
	if a.Code != b.Code || a.Message != b.Message {
		return false
	}
	if (a.Table == nil) != (b.Table == nil) || a.Table != nil && *a.Table != *b.Table {
		return false
	}
	if (a.Days == nil) != (b.Days == nil) || a.Days != nil && *a.Days != *b.Days {
		return false
	}
	return true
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
	window := window{From: from, To: to, Step: to - from, Rollup: true}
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
