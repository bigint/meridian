// Package history reads what nodes reported from ClickHouse: metric series,
// headline tiles, top lists and deploy markers, for one scope (the fleet, a
// server, a project, a service or a deployment) over a named range.
//
// Every value reaches ClickHouse as a query parameter. The SQL is put
// together only from the constants in this package, chosen by names that were
// checked against them first.
package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// The ranges a chart offers, and the step of each: about 120 points.
var spans = map[string]struct{ dur, step time.Duration }{
	"1h":  {time.Hour, 30 * time.Second},
	"6h":  {6 * time.Hour, 3 * time.Minute},
	"24h": {24 * time.Hour, 12 * time.Minute},
	"7d":  {7 * 24 * time.Hour, time.Hour},
	"30d": {30 * 24 * time.Hour, 6 * time.Hour},
}

// DefaultRange is the range when none is asked for.
const DefaultRange = "1h"

// rollupPast is the longest range read from the raw tables.
const rollupPast = 6 * time.Hour

// ValidRange is whether name is a range Window knows.
func ValidRange(name string) bool {
	_, ok := spans[name]
	return ok
}

// Window is the range named rangeName ending now: from and to on step
// boundaries, to past now so the current step is in it, and whether it
// reads the _1m tables. An unknown name is DefaultRange.
func Window(rangeName string, now time.Time) (from, to time.Time, step time.Duration, rollup bool) {
	sp, ok := spans[rangeName]
	if !ok {
		sp = spans[DefaultRange]
	}
	to = now.UTC().Truncate(sp.step).Add(sp.step)
	return to.Add(-sp.dur), to, sp.step, sp.dur > rollupPast
}

// The scopes.
const (
	ScopeFleet      = "fleet"
	ScopeServer     = "server"
	ScopeProject    = "project"
	ScopeService    = "service"
	ScopeDeployment = "deployment"
)

// ParamError is a request history can't answer as asked: its message says
// what to change.
type ParamError struct{ Message string }

func (e *ParamError) Error() string { return e.Message }

func paramError(format string, a ...any) error {
	return &ParamError{Message: fmt.Sprintf(format, a...)}
}

// checkScope checks the scope and that it names something, unless it is the
// fleet.
func checkScope(scope string, id int64) error {
	switch scope {
	case ScopeFleet:
		return nil
	case ScopeServer, ScopeProject, ScopeService, ScopeDeployment:
		if id <= 0 {
			return paramError("id is required for scope %s", scope)
		}
		return nil
	}
	return paramError("scope must be fleet, server, project, service or deployment")
}

// scopeFilter is the WHERE term that keeps a scope's rows; {id:UInt64} is the
// scope's id. ok is false where the table has no such column.
func scopeFilter(scope, table string) (string, bool) {
	switch scope {
	case ScopeFleet:
		return "1", true
	case ScopeServer:
		return "server_id = {id:UInt64}", true
	}
	if family(table) == famHost {
		return "", false
	}
	switch scope {
	case ScopeProject:
		return "project_id = {id:UInt64}", true
	case ScopeService:
		return "service_id = {id:UInt64}", true
	case ScopeDeployment:
		return "deployment_id = {id:UInt64}", true
	}
	return "", false
}

// Retention is how long the settings keep each kind of data: the defaults
// (14 days of events, 90 of metrics) until Settings saves its own.
func Retention(ctx context.Context, st *store.Store) (clickhouse.Retention, error) {
	row, err := db.New(st.ReadDB()).GetObservability(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return clickhouse.Retention{EventDays: 14, MetricsDays: 90}, nil
	} else if err != nil {
		return clickhouse.Retention{}, err
	}
	return clickhouse.Retention{EventDays: int(row.EventDays), MetricsDays: int(row.MetricsDays)}, nil
}

// KeptDays is how many days a table keeps, as ApplyRetention sets it.
func KeptDays(table string, r clickhouse.Retention) int {
	switch table {
	case clickhouse.TableHostMetrics, clickhouse.TableContainerMetrics:
		return min(7, r.MetricsDays)
	case clickhouse.TableLogs, clickhouse.TableBuildLogs, clickhouse.TableHTTP:
		return r.EventDays
	}
	return r.MetricsDays
}

// Shorten moves from up to the oldest step every table still keeps, saying
// so once a table.
func Shorten(tables []string, from, now time.Time, step time.Duration, r clickhouse.Retention) (time.Time, []string) {
	var warnings []string
	seen := map[string]bool{}
	for _, t := range tables {
		if seen[t] {
			continue
		}
		seen[t] = true
		days := KeptDays(t, r)
		oldest := now.Add(-time.Duration(days) * 24 * time.Hour)
		if !from.Before(oldest) {
			continue
		}
		if o := oldest.Truncate(step); o.Before(oldest) {
			oldest = o.Add(step)
		}
		if oldest.After(from) {
			from = oldest
		}
		warnings = append(warnings, fmt.Sprintf("W_RANGE_SHORTENED: %s is kept for %d days", t, days))
	}
	return from, warnings
}
