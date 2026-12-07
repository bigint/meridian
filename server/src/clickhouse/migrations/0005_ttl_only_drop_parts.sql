-- Each day is its own partition, so a day goes whole once all of it is past
-- the TTL, instead of its parts being rewritten as its rows expire.
ALTER TABLE host_metrics MODIFY SETTING ttl_only_drop_parts = 1;
ALTER TABLE container_metrics MODIFY SETTING ttl_only_drop_parts = 1;
ALTER TABLE logs MODIFY SETTING ttl_only_drop_parts = 1;
ALTER TABLE http MODIFY SETTING ttl_only_drop_parts = 1;
ALTER TABLE host_metrics_1m MODIFY SETTING ttl_only_drop_parts = 1;
ALTER TABLE container_metrics_1m MODIFY SETTING ttl_only_drop_parts = 1;
ALTER TABLE http_1m MODIFY SETTING ttl_only_drop_parts = 1;
ALTER TABLE http_split_1m MODIFY SETTING ttl_only_drop_parts = 1;
