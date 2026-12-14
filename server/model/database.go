package model

type Database struct {
	Postgres   PostgresHealth   `json:"postgres"`
	Clickhouse ClickHouseHealth `json:"clickhouse"`
}

// PostgresHealth: `version` and `bytes` are read only while Postgres answers.
type PostgresHealth struct {
	Ready   bool   `json:"ready"`
	Version string `json:"version"`
	Bytes   *int64 `json:"bytes"`
}

// ClickHouseHealth: `version` and `tables` are read only while ClickHouse answers.
type ClickHouseHealth struct {
	Ready       bool              `json:"ready"`
	Version     string            `json:"version"`
	EventDays   int64             `json:"event_days"`
	MetricsDays int64             `json:"metrics_days"`
	Tables      []ClickHouseTable `json:"tables"`
}

type ClickHouseTable struct {
	Table string `json:"table"`
	Rows  int64  `json:"rows"`
	Bytes int64  `json:"bytes"`
}

// RetentionInput: the handler checks the bounds, so they are as wide as a form can send.
type RetentionInput struct {
	EventDays   int64 `json:"event_days"`
	MetricsDays int64 `json:"metrics_days"`
}
