package history

import (
	"context"
	"fmt"
	"time"

	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/store"
)

// topKeys is, per by, the expression the requests are grouped on.
var topKeys = map[string]string{
	"path":      "path",
	"country":   "country",
	"status":    "toString(status)",
	"client_ip": "client_ip",
}

// topSQL ranks the groups by requests. Its blanks are the group and the
// scope filter.
const topSQL = `SELECT %s AS key, count() AS requests, countIf(status >= 500) AS errors,
  quantile(0.95)(duration_us) / 1000 AS p95, sum(tx_bytes) AS bytes
FROM ` + clickhouse.TableHTTP + `
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND %s
GROUP BY key ORDER BY requests DESC, key LIMIT {limit:UInt32}`

// MaxTop is the most rows a top list has.
const MaxTop = 50

// TopQuery asks for a scope's busiest paths, countries, statuses or clients.
type TopQuery struct {
	Scope string
	ID    int64
	Range string
	By    string
	Limit int
}

// TopRow is one group's requests, server errors (5xx), p95 in milliseconds
// and bytes sent.
type TopRow struct {
	Key                     string
	Requests, Errors, Bytes int64
	P95                     *float64
}

// TopResult is the rows, busiest first.
type TopResult struct {
	Rows     []TopRow
	Warnings []string
}

// Top reads q's rows from the stored requests.
func Top(ctx context.Context, ch *clickhouse.Client, st *store.Store, q TopQuery) (TopResult, error) {
	if err := checkScope(q.Scope, q.ID); err != nil {
		return TopResult{}, err
	}
	if q.Range == "" {
		q.Range = DefaultRange
	}
	if !ValidRange(q.Range) {
		return TopResult{}, paramError("range must be 1h, 6h, 24h, 7d or 30d")
	}
	key, ok := topKeys[q.By]
	if !ok {
		return TopResult{}, paramError("by must be path, country, status or client_ip")
	}
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Limit < 1 || q.Limit > MaxTop {
		return TopResult{}, paramError("limit must be 1–%d", MaxTop)
	}
	now := time.Now().UTC()
	from, to, step, _ := Window(q.Range, now)
	r, err := Retention(ctx, st)
	if err != nil {
		return TopResult{}, err
	}
	from, warnings := Shorten([]string{clickhouse.TableHTTP}, from, now, step, r)
	filter, _ := scopeFilter(q.Scope, clickhouse.TableHTTP)
	params := map[string]any{"from": from.Unix(), "to": to.Unix(), "limit": q.Limit}
	if q.Scope != ScopeFleet {
		params["id"] = q.ID
	}
	var rows []struct {
		Key      string   `json:"key"`
		Requests int64    `json:"requests"`
		Errors   int64    `json:"errors"`
		P95      *float64 `json:"p95"`
		Bytes    int64    `json:"bytes"`
	}
	if err := ch.Query(ctx, fmt.Sprintf(topSQL, key, filter), params, &rows); err != nil {
		return TopResult{}, err
	}
	out := TopResult{Rows: make([]TopRow, 0, len(rows)), Warnings: append([]string{}, warnings...)}
	for _, r := range rows {
		out.Rows = append(out.Rows, TopRow{Key: r.Key, Requests: r.Requests, Errors: r.Errors, Bytes: r.Bytes, P95: r.P95})
	}
	return out, nil
}
