CREATE TABLE IF NOT EXISTS host_metrics
(
    ts DateTime,
    server_id UInt64,
    cpu_cores Float64,
    cores UInt32,
    mem_used UInt64,
    mem_total UInt64,
    load1 Float64,
    disk_used UInt64,
    disk_total UInt64,
    net_rx UInt64,
    net_tx UInt64
)
ENGINE = MergeTree
PARTITION BY toDate(ts)
ORDER BY (server_id, ts)
TTL toDateTime(ts) + INTERVAL 7 DAY
SETTINGS non_replicated_deduplication_window = 1000;

CREATE TABLE IF NOT EXISTS container_metrics
(
    ts DateTime,
    server_id UInt64,
    project_id UInt64,
    service_id UInt64,
    deployment_id UInt64,
    replica LowCardinality(String),
    cpu_cores Float64,
    cpu_limit Float64,
    mem_used UInt64,
    mem_limit UInt64,
    net_rx UInt64,
    net_tx UInt64,
    disk_read UInt64,
    disk_write UInt64
)
ENGINE = MergeTree
PARTITION BY toDate(ts)
ORDER BY (project_id, service_id, ts)
TTL toDateTime(ts) + INTERVAL 7 DAY
SETTINGS non_replicated_deduplication_window = 1000;

CREATE TABLE IF NOT EXISTS logs
(
    ts DateTime64(9),
    server_id UInt64,
    project_id UInt64,
    service_id UInt64,
    deployment_id UInt64,
    replica LowCardinality(String),
    stream LowCardinality(String),
    level LowCardinality(String),
    message String,
    attributes Map(LowCardinality(String), String),
    INDEX message_tokens message TYPE tokenbf_v1(32768, 3, 0) GRANULARITY 4
)
ENGINE = MergeTree
PARTITION BY toDate(ts)
ORDER BY (project_id, service_id, ts)
TTL toDateTime(ts) + INTERVAL 14 DAY
SETTINGS non_replicated_deduplication_window = 1000;

CREATE TABLE IF NOT EXISTS build_logs
(
    ts DateTime64(9),
    project_id UInt64,
    service_id UInt64,
    deployment_id UInt64,
    level LowCardinality(String),
    message String
)
ENGINE = MergeTree
PARTITION BY toDate(ts)
ORDER BY (project_id, service_id, ts)
TTL toDateTime(ts) + INTERVAL 14 DAY
SETTINGS non_replicated_deduplication_window = 1000;

CREATE TABLE IF NOT EXISTS http
(
    ts DateTime64(3),
    server_id UInt64,
    project_id UInt64,
    service_id UInt64,
    deployment_id UInt64,
    replica LowCardinality(String),
    method LowCardinality(String),
    host String,
    path String,
    query String,
    status UInt16,
    duration_us UInt64,
    rx_bytes UInt64,
    tx_bytes UInt64,
    client_ip String,
    country LowCardinality(String),
    user_agent String,
    proto String,
    cf_ray String
)
ENGINE = MergeTree
PARTITION BY toDate(ts)
ORDER BY (project_id, service_id, ts)
TTL toDateTime(ts) + INTERVAL 14 DAY
SETTINGS non_replicated_deduplication_window = 1000;

CREATE TABLE IF NOT EXISTS host_metrics_1m
(
    ts DateTime,
    server_id UInt64,
    cpu_cores_avg AggregateFunction(avg, Float64),
    cpu_cores_max AggregateFunction(max, Float64),
    cores AggregateFunction(max, UInt32),
    mem_used_avg AggregateFunction(avg, UInt64),
    mem_used_max AggregateFunction(max, UInt64),
    mem_total AggregateFunction(max, UInt64),
    load1_avg AggregateFunction(avg, Float64),
    load1_max AggregateFunction(max, Float64),
    disk_used_max AggregateFunction(max, UInt64),
    disk_total AggregateFunction(max, UInt64),
    net_rx_avg AggregateFunction(avg, UInt64),
    net_rx_max AggregateFunction(max, UInt64),
    net_tx_avg AggregateFunction(avg, UInt64),
    net_tx_max AggregateFunction(max, UInt64)
)
ENGINE = AggregatingMergeTree
PARTITION BY toDate(ts)
ORDER BY (server_id, ts)
TTL toDateTime(ts) + INTERVAL 90 DAY
SETTINGS non_replicated_deduplication_window = 1000;

CREATE MATERIALIZED VIEW IF NOT EXISTS host_metrics_1m_mv TO host_metrics_1m AS
SELECT
    toStartOfMinute(ts) AS ts,
    server_id,
    avgState(cpu_cores) AS cpu_cores_avg,
    maxState(cpu_cores) AS cpu_cores_max,
    maxState(cores) AS cores,
    avgState(mem_used) AS mem_used_avg,
    maxState(mem_used) AS mem_used_max,
    maxState(mem_total) AS mem_total,
    avgState(load1) AS load1_avg,
    maxState(load1) AS load1_max,
    maxState(disk_used) AS disk_used_max,
    maxState(disk_total) AS disk_total,
    avgState(net_rx) AS net_rx_avg,
    maxState(net_rx) AS net_rx_max,
    avgState(net_tx) AS net_tx_avg,
    maxState(net_tx) AS net_tx_max
FROM host_metrics
GROUP BY ts, server_id;

CREATE TABLE IF NOT EXISTS container_metrics_1m
(
    ts DateTime,
    server_id UInt64,
    project_id UInt64,
    service_id UInt64,
    deployment_id UInt64,
    replica LowCardinality(String),
    cpu_cores_avg AggregateFunction(avg, Float64),
    cpu_cores_max AggregateFunction(max, Float64),
    cpu_limit AggregateFunction(max, Float64),
    mem_used_avg AggregateFunction(avg, UInt64),
    mem_used_max AggregateFunction(max, UInt64),
    mem_limit AggregateFunction(max, UInt64),
    net_rx_avg AggregateFunction(avg, UInt64),
    net_rx_max AggregateFunction(max, UInt64),
    net_tx_avg AggregateFunction(avg, UInt64),
    net_tx_max AggregateFunction(max, UInt64),
    disk_read_avg AggregateFunction(avg, UInt64),
    disk_read_max AggregateFunction(max, UInt64),
    disk_write_avg AggregateFunction(avg, UInt64),
    disk_write_max AggregateFunction(max, UInt64)
)
ENGINE = AggregatingMergeTree
PARTITION BY toDate(ts)
ORDER BY (project_id, service_id, ts, server_id, deployment_id, replica)
TTL toDateTime(ts) + INTERVAL 90 DAY
SETTINGS non_replicated_deduplication_window = 1000;

CREATE MATERIALIZED VIEW IF NOT EXISTS container_metrics_1m_mv TO container_metrics_1m AS
SELECT
    toStartOfMinute(ts) AS ts,
    server_id,
    project_id,
    service_id,
    deployment_id,
    replica,
    avgState(cpu_cores) AS cpu_cores_avg,
    maxState(cpu_cores) AS cpu_cores_max,
    maxState(cpu_limit) AS cpu_limit,
    avgState(mem_used) AS mem_used_avg,
    maxState(mem_used) AS mem_used_max,
    maxState(mem_limit) AS mem_limit,
    avgState(net_rx) AS net_rx_avg,
    maxState(net_rx) AS net_rx_max,
    avgState(net_tx) AS net_tx_avg,
    maxState(net_tx) AS net_tx_max,
    avgState(disk_read) AS disk_read_avg,
    maxState(disk_read) AS disk_read_max,
    avgState(disk_write) AS disk_write_avg,
    maxState(disk_write) AS disk_write_max
FROM container_metrics
GROUP BY ts, server_id, project_id, service_id, deployment_id, replica;

CREATE TABLE IF NOT EXISTS http_1m
(
    ts DateTime,
    server_id UInt64,
    project_id UInt64,
    service_id UInt64,
    deployment_id UInt64,
    requests SimpleAggregateFunction(sum, UInt64),
    errors_4xx SimpleAggregateFunction(sum, UInt64),
    errors_5xx SimpleAggregateFunction(sum, UInt64),
    rx_bytes SimpleAggregateFunction(sum, UInt64),
    tx_bytes SimpleAggregateFunction(sum, UInt64),
    duration_us_q AggregateFunction(quantiles(0.5, 0.95, 0.99), UInt64)
)
ENGINE = AggregatingMergeTree
PARTITION BY toDate(ts)
ORDER BY (project_id, service_id, ts, server_id, deployment_id)
TTL toDateTime(ts) + INTERVAL 90 DAY
SETTINGS non_replicated_deduplication_window = 1000;

CREATE MATERIALIZED VIEW IF NOT EXISTS http_1m_mv TO http_1m AS
SELECT
    toStartOfMinute(toDateTime(ts)) AS ts,
    server_id,
    project_id,
    service_id,
    deployment_id,
    count() AS requests,
    countIf(status >= 400 AND status < 500) AS errors_4xx,
    countIf(status >= 500) AS errors_5xx,
    sum(rx_bytes) AS rx_bytes,
    sum(tx_bytes) AS tx_bytes,
    quantilesState(0.5, 0.95, 0.99)(duration_us) AS duration_us_q
FROM http
GROUP BY ts, server_id, project_id, service_id, deployment_id;
