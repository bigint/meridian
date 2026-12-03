package telemetry

import (
	"encoding/json"
	"errors"
	"time"
)

const (
	maxMessage   = 8 << 10
	maxPath      = 2 << 10
	maxUserAgent = 512
	maxShort     = 1 << 10 // the other strings: host, query, client IP and so on

	replicaLen = 12
)

var errBadRow = errors.New("a row has no valid ts")

// ts is a timestamp the agent sent as RFC 3339.
type ts struct{ time.Time }

func (t *ts) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return errBadRow
	}
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return errBadRow
	}
	t.Time = v.UTC()
	return nil
}

func (t ts) sec() string   { return t.Format("2006-01-02 15:04:05") }
func (t ts) milli() string { return t.Format("2006-01-02 15:04:05.000") }
func (t ts) nano() string  { return t.Format("2006-01-02 15:04:05.000000000") }

func replica(container string) string {
	if len(container) > replicaLen {
		return container[:replicaLen]
	}
	return container
}

// What agents send, per table, and what ClickHouse's columns take.

type hostIn struct {
	TS        *ts     `json:"ts"`
	CPUCores  float64 `json:"cpu_cores"`
	Cores     uint32  `json:"cores"`
	MemUsed   uint64  `json:"mem_used"`
	MemTotal  uint64  `json:"mem_total"`
	Load1     float64 `json:"load1"`
	DiskUsed  uint64  `json:"disk_used"`
	DiskTotal uint64  `json:"disk_total"`
	NetRx     uint64  `json:"net_rx"`
	NetTx     uint64  `json:"net_tx"`
}

type hostOut struct {
	TS        string  `json:"ts"`
	ServerID  int64   `json:"server_id"`
	CPUCores  float64 `json:"cpu_cores"`
	Cores     uint32  `json:"cores"`
	MemUsed   uint64  `json:"mem_used"`
	MemTotal  uint64  `json:"mem_total"`
	Load1     float64 `json:"load1"`
	DiskUsed  uint64  `json:"disk_used"`
	DiskTotal uint64  `json:"disk_total"`
	NetRx     uint64  `json:"net_rx"`
	NetTx     uint64  `json:"net_tx"`
}

type containerIn struct {
	TS         *ts     `json:"ts"`
	Container  string  `json:"container"`
	Project    int64   `json:"project"`
	Service    int64   `json:"service"`
	Deployment int64   `json:"deployment"`
	CPUCores   float64 `json:"cpu_cores"`
	CPULimit   float64 `json:"cpu_limit"`
	MemUsed    uint64  `json:"mem_used"`
	MemLimit   uint64  `json:"mem_limit"`
	NetRx      uint64  `json:"net_rx"`
	NetTx      uint64  `json:"net_tx"`
	DiskRead   uint64  `json:"disk_read"`
	DiskWrite  uint64  `json:"disk_write"`
}

type containerOut struct {
	TS           string  `json:"ts"`
	ServerID     int64   `json:"server_id"`
	ProjectID    int64   `json:"project_id"`
	ServiceID    int64   `json:"service_id"`
	DeploymentID int64   `json:"deployment_id"`
	Replica      string  `json:"replica"`
	CPUCores     float64 `json:"cpu_cores"`
	CPULimit     float64 `json:"cpu_limit"`
	MemUsed      uint64  `json:"mem_used"`
	MemLimit     uint64  `json:"mem_limit"`
	NetRx        uint64  `json:"net_rx"`
	NetTx        uint64  `json:"net_tx"`
	DiskRead     uint64  `json:"disk_read"`
	DiskWrite    uint64  `json:"disk_write"`
}

type logIn struct {
	TS         *ts    `json:"ts"`
	Container  string `json:"container"`
	Project    int64  `json:"project"`
	Service    int64  `json:"service"`
	Deployment int64  `json:"deployment"`
	Stream     string `json:"stream"`
	Message    string `json:"message"`
}

type logOut struct {
	TS           string            `json:"ts"`
	ServerID     int64             `json:"server_id"`
	ProjectID    int64             `json:"project_id"`
	ServiceID    int64             `json:"service_id"`
	DeploymentID int64             `json:"deployment_id"`
	Replica      string            `json:"replica"`
	Stream       string            `json:"stream"`
	Level        string            `json:"level"`
	Message      string            `json:"message"`
	Attributes   map[string]string `json:"attributes"`
}

type httpIn struct {
	TS         *ts    `json:"ts"`
	Container  string `json:"container"`
	Project    int64  `json:"project"`
	Service    int64  `json:"service"`
	Deployment int64  `json:"deployment"`
	Method     string `json:"method"`
	Host       string `json:"host"`
	Path       string `json:"path"`
	Query      string `json:"query"`
	Status     uint16 `json:"status"`
	DurationUS uint64 `json:"duration_us"`
	RxBytes    uint64 `json:"rx_bytes"`
	TxBytes    uint64 `json:"tx_bytes"`
	ClientIP   string `json:"client_ip"`
	Country    string `json:"country"`
	UserAgent  string `json:"user_agent"`
	Proto      string `json:"proto"`
	CFRay      string `json:"cf_ray"`
}

type httpOut struct {
	TS           string `json:"ts"`
	ServerID     int64  `json:"server_id"`
	ProjectID    int64  `json:"project_id"`
	ServiceID    int64  `json:"service_id"`
	DeploymentID int64  `json:"deployment_id"`
	Replica      string `json:"replica"`
	Method       string `json:"method"`
	Host         string `json:"host"`
	Path         string `json:"path"`
	Query        string `json:"query"`
	Status       uint16 `json:"status"`
	DurationUS   uint64 `json:"duration_us"`
	RxBytes      uint64 `json:"rx_bytes"`
	TxBytes      uint64 `json:"tx_bytes"`
	ClientIP     string `json:"client_ip"`
	Country      string `json:"country"`
	UserAgent    string `json:"user_agent"`
	Proto        string `json:"proto"`
	CFRay        string `json:"cf_ray"`
}

// BuildLogRow is a row of build_logs.
type BuildLogRow struct {
	TS           string `json:"ts"`
	ProjectID    int64  `json:"project_id"`
	ServiceID    int64  `json:"service_id"`
	DeploymentID int64  `json:"deployment_id"`
	Level        string `json:"level"`
	Message      string `json:"message"`
}

// buildLogTime is how a build log row's ts is written.
func buildLogTime(t time.Time) string { return ts{t.UTC()}.nano() }
