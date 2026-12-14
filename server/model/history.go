package model

import (
	"encoding/json/v2"
	"fmt"

	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// HistoryPoint is a time and a value, written as a JSON array; T stays an integer on the wire.
type HistoryPoint struct {
	T int64
	V *float64
}

func (p HistoryPoint) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]any{p.T, p.V})
}

type HistoryUnit string

const (
	UnitCores        HistoryUnit = "cores"
	UnitPercent      HistoryUnit = "percent"
	UnitBytes        HistoryUnit = "bytes"
	UnitMilliseconds HistoryUnit = "ms"
	UnitCount        HistoryUnit = "count"
)

type HistoryLine struct {
	// The metric, or metric:group with by
	Key    string `json:"key"`
	Metric string `json:"metric"`
	// The group's key with by; "other" for the rest past the top 10
	Group  *string        `json:"group"`
	Label  string         `json:"label"`
	Points []HistoryPoint `json:"points"`
}

type DeployMarker struct {
	At           int64     `json:"at"`
	DeploymentID uuid.UUID `json:"deployment_id"`
}

type historyWarningCode string

const (
	warningRangeShortened    historyWarningCode = "W_RANGE_SHORTENED"
	warningMetricUnavailable historyWarningCode = "W_METRIC_UNAVAILABLE"
)

// HistoryWarning is what an answer left out: W_RANGE_SHORTENED or W_METRIC_UNAVAILABLE;
// message says it for people.
type HistoryWarning struct {
	Code historyWarningCode `json:"code"`
	// Such as "http is kept for 14 days"
	Message string  `json:"message"`
	Table   *string `json:"table,omitzero"`
	Days    *int64  `json:"days,omitzero"`
}

// WarningRangeShortened says an answer starts later than asked: table keeps only days.
func WarningRangeShortened(table string, days int64) HistoryWarning {
	return HistoryWarning{
		Code:    warningRangeShortened,
		Message: fmt.Sprintf("%s is kept for %d days", table, days),
		Table:   &table,
		Days:    &days,
	}
}

// WarningMetricUnavailable says a metric couldn't be read, and why.
func WarningMetricUnavailable(message string) HistoryWarning {
	return HistoryWarning{
		Code:    warningMetricUnavailable,
		Message: message,
	}
}

type HistorySeries struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
	// Seconds
	Step     int64            `json:"step"`
	Series   []HistoryLine    `json:"series"`
	Deploys  []DeployMarker   `json:"deploys"`
	Warnings []HistoryWarning `json:"warnings"`
}

type TileKey string

const (
	TileKeyRequests  TileKey = "requests"
	TileKeyErrorRate TileKey = "error_rate"
	TileKeyP95       TileKey = "p95"
	TileKeyCPU       TileKey = "cpu"
	TileKeyMemory    TileKey = "memory"
	TileKeyEgress    TileKey = "egress"
)

type HistoryTile struct {
	Key   TileKey  `json:"key"`
	Value *float64 `json:"value"`
	// Null where the range before is older than retention keeps
	Previous *float64    `json:"previous"`
	Unit     HistoryUnit `json:"unit"`
}

type HistorySummary struct {
	Tiles    []HistoryTile    `json:"tiles"`
	Warnings []HistoryWarning `json:"warnings"`
}

type HistoryTopRow struct {
	Key string `json:"key"`
	// The service's name; only by service
	Label    *string `json:"label,omitzero"`
	Requests int64   `json:"requests"`
	// Milliseconds; only by status
	P95 *float64 `json:"p95,omitzero"`
}

type HistoryTop struct {
	Rows     []HistoryTopRow  `json:"rows"`
	Warnings []HistoryWarning `json:"warnings"`
}

// HistoryScope is what history covers; every scope but the fleet names one row by `id`.
type HistoryScope string

const (
	ScopeFleet   HistoryScope = "fleet"
	ScopeServer  HistoryScope = "server"
	ScopeProject HistoryScope = "project"
	ScopeService HistoryScope = "service"
)

func (s *HistoryScope) UnmarshalText(text []byte) error {
	return setWord(s, text, "history scope", ScopeFleet, ScopeServer, ScopeProject, ScopeService)
}

// HistoryRange is how far back history reads; the zero value, an hour, is the default.
type HistoryRange int

const (
	rangeHour HistoryRange = iota
	RangeSixHours
	RangeDay
	RangeWeek
	RangeMonth
)

var rangeWords = []string{"1h", "6h", "24h", "7d", "30d"}

func (r HistoryRange) String() string {
	return rangeWords[r]
}

func (r HistoryRange) MarshalText() ([]byte, error) {
	return []byte(r.String()), nil
}

func (r *HistoryRange) UnmarshalText(text []byte) error {
	for i, word := range rangeWords {
		if word == string(text) {
			*r = HistoryRange(i)
			return nil
		}
	}
	return &proto.UnknownWord{Kind: "history range", Word: string(text)}
}

type SeriesBy string

const (
	SeriesByService     SeriesBy = "service"
	SeriesByServer      SeriesBy = "server"
	SeriesByReplica     SeriesBy = "replica"
	SeriesByStatusClass SeriesBy = "status_class"
)

func (b *SeriesBy) UnmarshalText(text []byte) error {
	return setWord(b, text, "series by", SeriesByService, SeriesByServer, SeriesByReplica, SeriesByStatusClass)
}

type TopBy string

const (
	TopByService TopBy = "service"
	TopByCountry TopBy = "country"
	topByStatus  TopBy = "status"
)

func (b *TopBy) UnmarshalText(text []byte) error {
	return setWord(b, text, "top by", TopByService, TopByCountry, topByStatus)
}

type HistorySeriesParams struct {
	Scope HistoryScope `json:"scope"`
	// The server, project or service; not for fleet.
	ID *uuid.UUID `json:"id" ts:"nullable"`
	// Comma list: cpu, cpu_percent, memory, memory_percent, network_rx, network_tx, disk_read, disk_write, load1, disk_used, requests, errors_4xx, errors_5xx, error_rate, p50, p95, p99, egress
	Metrics string       `json:"metrics"`
	Range   HistoryRange `json:"range" ts:"nullable"`
	By      *SeriesBy    `json:"by" ts:"nullable"`
}

type HistorySummaryParams struct {
	Scope HistoryScope `json:"scope"`
	// The server, project or service; not for fleet.
	ID    *uuid.UUID   `json:"id" ts:"nullable"`
	Range HistoryRange `json:"range" ts:"nullable"`
}

type HistoryTopParams struct {
	Range HistoryRange `json:"range" ts:"nullable"`
	By    TopBy        `json:"by"`
	Limit uint32       `json:"limit"`
}
