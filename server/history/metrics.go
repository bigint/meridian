package history

import (
	"fmt"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/model"
)

type family int

const (
	familyHost family = iota
	familyContainer
	familyHTTP
)

func familyOf(table string) family {
	switch table {
	case clickhouse.TableHostMetrics, clickhouse.TableHostMetrics1m:
		return familyHost
	case clickhouse.TableContainerMetrics, clickhouse.TableContainerMetrics1m:
		return familyContainer
	default:
		return familyHTTP
	}
}

// Entity is averaged per entity per minute, summed over entities, then averaged over the step.
func (f family) Entity() string {
	switch f {
	case familyHost:
		return "server_id"
	case familyContainer:
		return "concat(toString(server_id), '/', replica)"
	default:
		return "0"
	}
}

// group is the expression that groups table's rows by by, if the table has it.
func group(table string, by model.SeriesBy) (string, bool) {
	var expression string
	switch by {
	case model.SeriesByService:
		expression = "toString(service_id)"
	case model.SeriesByServer:
		expression = "toString(server_id)"
	case model.SeriesByReplica:
		expression = "concat(toString(server_id), '/', replica)"
	default:
		expression = "concat(toString(intDiv(status, 100)), 'xx')"
	}
	has := true
	switch table {
	case clickhouse.TableHostMetrics, clickhouse.TableHostMetrics1m:
		has = by == model.SeriesByServer
	case clickhouse.TableHTTPSplit1m:
		has = by != model.SeriesByReplica
	case clickhouse.TableContainerMetrics, clickhouse.TableContainerMetrics1m:
		has = by == model.SeriesByService || by == model.SeriesByServer || by == model.SeriesByReplica
	case clickhouse.TableHTTP1m:
		has = by == model.SeriesByService || by == model.SeriesByServer
	}
	if !has {
		return "", false
	}
	return expression, true
}

func byName(by model.SeriesBy) string {
	switch by {
	case model.SeriesByService:
		return "service"
	case model.SeriesByServer:
		return "server"
	case model.SeriesByReplica:
		return "replica"
	default:
		return "status_class"
	}
}

// agg: Inner aggregates one entity's rows, Outer combines entities, Rank orders request groups.
type agg struct {
	Inner string
	Outer string
	Rank  string
}

type metric int

const (
	metricCPU metric = iota
	metricMemory
	metricCPUPercent
	metricMemoryPercent
	metricNetworkRx
	metricNetworkTx
	metricDiskRead
	metricDiskWrite
	metricLoad1
	metricDiskUsed
	metricRequests
	metricErrors4xx
	metricErrors5xx
	metricErrorRate
	metricP50
	metricP95
	metricP99
	metricEgress
	// metricRequestsCount is the summary's tile, not a chart's metric.
	metricRequestsCount
)

var charted = [18]metric{
	metricCPU,
	metricMemory,
	metricCPUPercent,
	metricMemoryPercent,
	metricNetworkRx,
	metricNetworkTx,
	metricDiskRead,
	metricDiskWrite,
	metricLoad1,
	metricDiskUsed,
	metricRequests,
	metricErrors4xx,
	metricErrors5xx,
	metricErrorRate,
	metricP50,
	metricP95,
	metricP99,
	metricEgress,
}

func parseMetric(name string) (metric, bool) {
	for _, m := range charted {
		if m.Name() == name {
			return m, true
		}
	}
	return 0, false
}

func (m metric) Name() string {
	switch m {
	case metricCPU:
		return "cpu"
	case metricMemory:
		return "memory"
	case metricCPUPercent:
		return "cpu_percent"
	case metricMemoryPercent:
		return "memory_percent"
	case metricNetworkRx:
		return "network_rx"
	case metricNetworkTx:
		return "network_tx"
	case metricDiskRead:
		return "disk_read"
	case metricDiskWrite:
		return "disk_write"
	case metricLoad1:
		return "load1"
	case metricDiskUsed:
		return "disk_used"
	case metricRequests:
		return "requests"
	case metricErrors4xx:
		return "errors_4xx"
	case metricErrors5xx:
		return "errors_5xx"
	case metricErrorRate:
		return "error_rate"
	case metricP50:
		return "p50"
	case metricP95:
		return "p95"
	case metricP99:
		return "p99"
	case metricEgress:
		return "egress"
	default:
		return "requests_count"
	}
}

func (m metric) Label() string {
	switch m {
	case metricCPU, metricCPUPercent:
		return "CPU"
	case metricMemory, metricMemoryPercent:
		return "Memory"
	case metricNetworkRx:
		return "Network in"
	case metricNetworkTx:
		return "Network out"
	case metricDiskRead:
		return "Disk read"
	case metricDiskWrite:
		return "Disk write"
	case metricLoad1:
		return "Load"
	case metricDiskUsed:
		return "Disk used"
	case metricRequests, metricRequestsCount:
		return "Requests"
	case metricErrors4xx:
		return "4xx"
	case metricErrors5xx:
		return "5xx"
	case metricErrorRate:
		return "Error rate"
	case metricP50:
		return "p50"
	case metricP95:
		return "p95"
	case metricP99:
		return "p99"
	default:
		return "Egress"
	}
}

// Counter: a step with no rows is 0, not missing.
func (m metric) Counter() bool {
	switch m {
	case metricRequests, metricErrors4xx, metricErrors5xx, metricEgress, metricRequestsCount:
		return true
	}
	return false
}

// Rate is per minute: the last, partial step is over the time it has run.
func (m metric) Rate() bool {
	switch m {
	case metricRequests, metricErrors4xx, metricErrors5xx:
		return true
	}
	return false
}

func (m metric) hostOnly() bool {
	switch m {
	case metricCPUPercent, metricMemoryPercent, metricLoad1, metricDiskUsed:
		return true
	}
	return false
}

func (m metric) column() string {
	switch m {
	case metricCPU:
		return "cpu_cores"
	case metricMemory:
		return "mem_used"
	case metricNetworkRx:
		return "net_rx"
	case metricNetworkTx:
		return "net_tx"
	case metricDiskRead:
		return "disk_read"
	case metricDiskWrite:
		return "disk_write"
	case metricLoad1:
		return "load1"
	}
	panic(m.Name() + " has no column of its own")
}

func (m metric) isHTTP() bool {
	switch m {
	case metricRequests, metricErrors4xx, metricErrors5xx, metricErrorRate, metricP50, metricP95,
		metricP99, metricEgress, metricRequestsCount:
		return true
	}
	return false
}

func (m metric) onHosts() bool {
	switch m {
	case metricCPU, metricMemory, metricCPUPercent, metricMemoryPercent, metricNetworkRx,
		metricNetworkTx, metricLoad1, metricDiskUsed:
		return true
	}
	return false
}

// Table is the table to read the metric from, or a warning saying why it can't be read.
func (m metric) Table(scope Scope, by *model.SeriesBy, rollup bool) (string, *model.HistoryWarning) {
	byHost := by == nil || *by == model.SeriesByServer
	if m.isHTTP() {
		switch {
		case !rollup:
			return clickhouse.TableHTTP, nil
		case by == nil || *by == model.SeriesByService || *by == model.SeriesByServer:
			return clickhouse.TableHTTP1m, nil
		case *by == model.SeriesByStatusClass:
			return clickhouse.TableHTTPSplit1m, nil
		default:
			return clickhouse.TableHTTP, nil
		}
	}
	if m.onHosts() && scope.PerHost() && byHost {
		if rollup {
			return clickhouse.TableHostMetrics1m, nil
		}
		return clickhouse.TableHostMetrics, nil
	}
	name := m.Name()
	if m.hostOnly() {
		var message string
		if scope.PerHost() {
			byWord := ""
			if by != nil {
				byWord = byName(*by)
			}
			message = fmt.Sprintf("%s can't be split by %s", name, byWord)
		} else {
			message = fmt.Sprintf("%s is kept per server, not per %s", name, scope.Name())
		}
		warning := model.WarningMetricUnavailable(message)
		return "", &warning
	}
	if by != nil {
		if _, ok := group(clickhouse.TableContainerMetrics, *by); !ok {
			warning := model.WarningMetricUnavailable(fmt.Sprintf("%s can't be split by %s", name, byName(*by)))
			return "", &warning
		}
	}
	if rollup {
		return clickhouse.TableContainerMetrics1m, nil
	}
	return clickhouse.TableContainerMetrics, nil
}
