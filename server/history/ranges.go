package history

import (
	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/model"
	"github.com/google/uuid"
)

// Steps of a minute or more read the `_1m` rollups.
const rollupStep = 60

// window is a range of whole steps. To is past now, so the current step is in it.
type window struct {
	From   int64
	To     int64
	Step   int64
	Rollup bool
}

func newWindow(r model.HistoryRange, now int64) window {
	// About 120 points each.
	var span, step int64
	switch r {
	case model.RangeSixHours:
		span, step = 6*3600, 3*60
	case model.RangeDay:
		span, step = 24*3600, 12*60
	case model.RangeWeek:
		span, step = 7*24*3600, 3600
	case model.RangeMonth:
		span, step = 30*24*3600, 6*3600
	default:
		span, step = 3600, 30
	}
	to := truncate(now, step) + step
	return window{
		From:   to - span,
		To:     to,
		Step:   step,
		Rollup: step >= rollupStep,
	}
}

// wholeMinutes: the `_1m` rollups hold whole minutes, so a range read from them starts
// and ends on one.
func wholeMinutes(from int64, to int64) (int64, int64) {
	return truncate(from, 60), truncate(to+59, 60)
}

// Scope is what history reads: the fleet, or one server, project or service by ID.
type Scope struct {
	Kind model.HistoryScope
	ID   uuid.UUID
}

// NewScope: every scope but the fleet needs an id. The error is a ParamError.
func NewScope(scope model.HistoryScope, id *uuid.UUID) (Scope, error) {
	if scope == model.ScopeFleet {
		return Scope{Kind: model.ScopeFleet}, nil
	}
	name := scopeName(scope)
	if id == nil || *id == uuid.Nil {
		return Scope{}, ParamError{Message: "id is required for scope " + name}
	}
	return Scope{Kind: scope, ID: *id}, nil
}

func scopeName(scope model.HistoryScope) string {
	switch scope {
	case model.ScopeServer:
		return "server"
	case model.ScopeProject:
		return "project"
	case model.ScopeService:
		return "service"
	default:
		return "fleet"
	}
}

func (s Scope) Name() string {
	return scopeName(s.Kind)
}

func (s Scope) PerHost() bool {
	return s.Kind == model.ScopeFleet || s.Kind == model.ScopeServer
}

// Filter is the SQL condition that keeps the scope's rows.
func (s Scope) Filter() string {
	switch s.Kind {
	case model.ScopeServer:
		return "server_id = {id:UUID}"
	case model.ScopeProject:
		return "project_id = {id:UUID}"
	case model.ScopeService:
		return "service_id = {id:UUID}"
	default:
		return "1"
	}
}

// Bind puts the scope's id in params, for Filter's `{id:UUID}`.
func (s Scope) Bind(params clickhouse.Params) {
	if s.Kind == model.ScopeFleet {
		return
	}
	params["id"] = s.ID.String()
}
