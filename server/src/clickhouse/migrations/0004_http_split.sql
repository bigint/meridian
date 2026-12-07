-- Requests a minute by status and country: the status chart and the top
-- lists read it for ranges the raw requests are too many for.
CREATE TABLE IF NOT EXISTS http_split_1m
(
    ts DateTime CODEC(DoubleDelta, ZSTD(1)),
    server_id UUID,
    project_id UUID,
    service_id UUID,
    status UInt16,
    country LowCardinality(String),
    requests SimpleAggregateFunction(sum, UInt64),
    tx_bytes SimpleAggregateFunction(sum, UInt64),
    duration_us_q AggregateFunction(quantiles(0.5, 0.95, 0.99), UInt64)
)
ENGINE = AggregatingMergeTree
PARTITION BY toDate(ts)
ORDER BY (project_id, service_id, ts, server_id, status, country)
TTL toDateTime(ts) + INTERVAL 90 DAY
SETTINGS non_replicated_deduplication_window = 1000;

CREATE MATERIALIZED VIEW IF NOT EXISTS http_split_1m_mv TO http_split_1m AS
SELECT
    toStartOfMinute(toDateTime(ts)) AS ts,
    server_id,
    project_id,
    service_id,
    status,
    country,
    count() AS requests,
    sum(tx_bytes) AS tx_bytes,
    quantilesState(0.5, 0.95, 0.99)(duration_us) AS duration_us_q
FROM http
GROUP BY ts, server_id, project_id, service_id, status, country;
