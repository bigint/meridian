package history

import "github.com/bigint/meridian/server/clickhouse"

// Agg is how the metric is read from table, the one Metric.Table picked, so it holds the metric.
func (m metric) Agg(table string) agg {
	if familyOf(table) == familyHTTP {
		return m.httpAgg(table)
	}
	return m.metricAgg(table == clickhouse.TableHostMetrics1m || table == clickhouse.TableContainerMetrics1m)
}

func (m metric) metricAgg(rollup bool) agg {
	const percent = "sum(x) * 100 / nullIf(sum(y), 0)"
	var inner, outer string
	switch {
	case m == metricCPUPercent && !rollup:
		inner, outer = "avg(cpu_cores) AS x, max(cores) AS y", percent
	case m == metricCPUPercent:
		inner, outer = "avgMerge(cpu_cores_avg) AS x, maxMerge(cores) AS y", percent
	case m == metricMemoryPercent && !rollup:
		inner, outer = "avg(mem_used) AS x, max(mem_total) AS y", percent
	case m == metricMemoryPercent:
		inner, outer = "avgMerge(mem_used_avg) AS x, maxMerge(mem_total) AS y", percent
	case m == metricDiskUsed && !rollup:
		inner, outer = "max(disk_used) AS x", "sum(x)"
	case m == metricDiskUsed:
		inner, outer = "maxMerge(disk_used_max) AS x", "sum(x)"
	case !rollup:
		inner, outer = "avg("+m.column()+") AS x", "sum(x)"
	default:
		inner, outer = "avgMerge("+m.column()+"_avg) AS x", "sum(x)"
	}
	return agg{Inner: inner, Outer: outer, Rank: ""}
}

// aggPair is a value and how it ranks groups.
type aggPair [2]string

var (
	mergedP50 = aggPair{"quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[1] / 1000", "sum(requests)"}
	mergedP95 = aggPair{"quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[2] / 1000", "sum(requests)"}
	mergedP99 = aggPair{"quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[3] / 1000", "sum(requests)"}
)

// httpAgg: each pair is the value and how it ranks groups: on `http`, on `http_1m`, then on
// `http_split_1m`.
func (m metric) httpAgg(table string) agg {
	var raw, minute, split aggPair
	switch m {
	case metricRequests:
		raw = aggPair{"count() * 60 / {step:Int64}", "count()"}
		minute = aggPair{"sum(requests) * 60 / {step:Int64}", "sum(requests)"}
		split = aggPair{"sum(requests) * 60 / {step:Int64}", "sum(requests)"}
	case metricErrors4xx:
		raw = aggPair{
			"countIf(status >= 400 AND status < 500) * 60 / {step:Int64}",
			"countIf(status >= 400 AND status < 500)",
		}
		minute = aggPair{"sum(errors_4xx) * 60 / {step:Int64}", "sum(errors_4xx)"}
		split = aggPair{
			"sumIf(requests, status >= 400 AND status < 500) * 60 / {step:Int64}",
			"sumIf(requests, status >= 400 AND status < 500)",
		}
	case metricErrors5xx:
		raw = aggPair{"countIf(status >= 500) * 60 / {step:Int64}", "countIf(status >= 500)"}
		minute = aggPair{"sum(errors_5xx) * 60 / {step:Int64}", "sum(errors_5xx)"}
		split = aggPair{
			"sumIf(requests, status >= 500) * 60 / {step:Int64}",
			"sumIf(requests, status >= 500)",
		}
	case metricErrorRate:
		raw = aggPair{"countIf(status >= 500) * 100 / count()", "countIf(status >= 500)"}
		minute = aggPair{
			"if(sum(requests) = 0, NULL, sum(errors_5xx) * 100 / sum(requests))",
			"sum(errors_5xx)",
		}
		split = aggPair{
			"if(sum(requests) = 0, NULL, sumIf(requests, status >= 500) * 100 / sum(requests))",
			"sumIf(requests, status >= 500)",
		}
	case metricP50:
		raw = aggPair{"quantile(0.5)(duration_us) / 1000", "count()"}
		minute, split = mergedP50, mergedP50
	case metricP95:
		raw = aggPair{"quantile(0.95)(duration_us) / 1000", "count()"}
		minute, split = mergedP95, mergedP95
	case metricP99:
		raw = aggPair{"quantile(0.99)(duration_us) / 1000", "count()"}
		minute, split = mergedP99, mergedP99
	case metricEgress:
		raw = aggPair{"sum(tx_bytes)", "sum(tx_bytes)"}
		minute, split = raw, raw
	case metricRequestsCount:
		raw = aggPair{"count()", "count()"}
		minute = aggPair{"sum(requests)", "sum(requests)"}
		split = minute
	default:
		panic(m.Name() + " is not a request metric")
	}
	pair := raw
	switch table {
	case clickhouse.TableHTTP1m:
		pair = minute
	case clickhouse.TableHTTPSplit1m:
		pair = split
	}
	return agg{Inner: pair[0] + " AS x", Outer: "any(x)", Rank: pair[1]}
}
