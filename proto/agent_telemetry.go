package proto

// On 5xx, 429, 401, 403 or 404 retry the batch; on other refusals drop it, such as the 409 for rows
// from another machine than the token's server.

import (
	"time"

	"github.com/google/uuid"
)

const TelemetryPath = "/agent/telemetry"

const BatchHeader = "X-Meridian-Batch"

// MachineHeader: rows a token sends from another machine than its server's are refused.
const MachineHeader = "X-Meridian-Machine"

const SkippedHeader = "X-Meridian-Skipped"

const NDJSONContentType = "application/x-ndjson"

const (
	MaxBatchIDBytes   = 64
	MaxTelemetryBytes = 8 << 20
)

// Table is a telemetry table. Its names sort in the order of TableAll, so maps keyed by them list
// in that order.
type Table string

const (
	TableContainerMetrics Table = "container_metrics"
	TableHostMetrics      Table = "host_metrics"
	TableHTTP             Table = "http"
	TableLogs             Table = "logs"
)

var TableAll = [4]Table{TableContainerMetrics, TableHostMetrics, TableHTTP, TableLogs}

func (t Table) String() string {
	return string(t)
}

// ParseTable is the table a word names.
func ParseTable(word string) (Table, error) {
	for _, table := range TableAll {
		if string(table) == word {
			return table, nil
		}
	}
	return "", &UnknownWord{Kind: "telemetry table", Word: word}
}

func (t *Table) UnmarshalText(text []byte) error {
	table, err := ParseTable(string(text))
	if err != nil {
		return err
	}
	*t = table
	return nil
}

// Row is a telemetry row; Table is the table it goes to.
type Row interface {
	Table() Table
}

type IDs struct {
	Service    uuid.UUID `json:"service"`
	Deployment uuid.UUID `json:"deployment"`
}

// HostRow comes every 10 seconds; rates are bytes a second over that window.
type HostRow struct {
	Ts       time.Time `json:"ts"`
	CPUCores float64   `json:"cpu_cores"`
	Cores    uint32    `json:"cores"`
	MemUsed  int64     `json:"mem_used"`
	MemTotal int64     `json:"mem_total"`
	Load1    float64   `json:"load1"`
	DiskUsed *int64    `json:"disk_used,omitzero"`
	NetRx    int64     `json:"net_rx"`
	NetTx    int64     `json:"net_tx"`
}

func (HostRow) Table() Table {
	return TableHostMetrics
}

// ContainerRow comes every 10 seconds; rates are bytes a second over that window.
type ContainerRow struct {
	Ts        time.Time `json:"ts"`
	Container string    `json:"container"`
	IDs       IDs       `json:",embed"`
	CPUCores  float64   `json:"cpu_cores"`
	MemUsed   int64     `json:"mem_used"`
	NetRx     int64     `json:"net_rx"`
	NetTx     int64     `json:"net_tx"`
	DiskRead  int64     `json:"disk_read"`
	DiskWrite int64     `json:"disk_write"`
}

func (ContainerRow) Table() Table {
	return TableContainerMetrics
}

type LogRow struct {
	Ts        time.Time `json:"ts"`
	Container string    `json:"container"`
	IDs       IDs       `json:",embed"`
	Stream    LogStream `json:"stream"`
	Message   string    `json:"message"`
}

func (LogRow) Table() Table {
	return TableLogs
}

type LogStream string

const (
	LogStreamStdout LogStream = "stdout"
	LogStreamStderr LogStream = "stderr"
)

func (s LogStream) String() string {
	return string(s)
}

func (s *LogStream) UnmarshalText(text []byte) error {
	switch word := LogStream(text); word {
	case LogStreamStdout, LogStreamStderr:
		*s = word
		return nil
	}
	return &UnknownWord{Kind: "log stream", Word: string(text)}
}

type HTTPRow struct {
	Ts         time.Time `json:"ts"`
	Container  string    `json:"container"`
	IDs        IDs       `json:",embed"`
	Method     string    `json:"method"`
	Host       string    `json:"host"`
	Path       string    `json:"path"`
	Query      string    `json:"query"`
	Status     uint16    `json:"status"`
	DurationUs int64     `json:"duration_us"`
	RxBytes    int64     `json:"rx_bytes"`
	TxBytes    int64     `json:"tx_bytes"`
	ClientIP   string    `json:"client_ip"`
	Country    string    `json:"country"`
	UserAgent  string    `json:"user_agent"`
	Proto      string    `json:"proto"`
	CfRay      string    `json:"cf_ray"`
	Trace      string    `json:"trace"`
}

func (HTTPRow) Table() Table {
	return TableHTTP
}

type SourceHealth struct {
	LastBatchAt   *time.Time `json:"last_batch_at"`
	RowsDropped1h int64      `json:"rows_dropped_1h"`
	LastError     *string    `json:"last_error,omitzero"`
}
