package history

import (
	"context"
	"time"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/store"
)

const topSQL = `SELECT $key AS key, toInt64(sum(requests)) AS requests, $latency AS p95
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64})
GROUP BY key ORDER BY requests DESC, key LIMIT {limit:UInt32}`

// Top is the fleet's busiest services, countries or statuses over a range.
func Top(ctx context.Context, ch *clickhouse.Client, st *store.Store, r model.HistoryRange, by model.TopBy, limit uint32) (model.HistoryTop, error) {
	type row struct {
		Key      string   `json:"key"`
		Requests int64    `json:"requests"`
		P95      *float64 `json:"p95"`
	}
	now := time.Now().Unix()
	window := newWindow(r, now)
	// Only the status list shows a p95. A whole range needs no finer than the minute rollups.
	const none = "CAST(NULL AS Nullable(Float64))"
	var table, key, latency string
	switch by {
	case model.TopByService:
		table, key, latency = clickhouse.TableHTTP1m, "toString(service_id)", none
	case model.TopByCountry:
		table, key, latency = clickhouse.TableHTTPSplit1m, "country", none
	default:
		table, key, latency = clickhouse.TableHTTPSplit1m, "toString(status)",
			"toNullable(quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[2] / 1000)"
	}
	retention, err := clickhouse.SavedRetention(ctx, st)
	if err != nil {
		return model.HistoryTop{}, storeFailed(err)
	}
	from, warnings := Shorten([]string{table}, window.From, now, window.Step, retention)
	from, to := wholeMinutes(from, window.To)
	sql := fillIn(topSQL, map[string]string{"key": key, "latency": latency, "table": table})
	params := clickhouse.Params{"from": from, "to": to, "limit": limit}
	var rows []row
	if err := ch.Query(ctx, sql, params, &rows); err != nil {
		return model.HistoryTop{}, clickHouseFailed(err)
	}
	names := NewLabeler(st)
	out := make([]model.HistoryTopRow, 0, len(rows))
	for _, r := range rows {
		var label *string
		if by == model.TopByService {
			name, err := names.label(ctx, "service", r.Key)
			if err != nil {
				return model.HistoryTop{}, storeFailed(err)
			}
			label = &name
		}
		out = append(out, model.HistoryTopRow{
			Key:      r.Key,
			Label:    label,
			Requests: r.Requests,
			P95:      r.P95,
		})
	}
	return model.HistoryTop{Rows: out, Warnings: warnings}, nil
}
