-- A build's log is kept as the builder posted it, one row a post, so a post
-- adds a row instead of rewriting the whole log. build_log_bytes is their
-- total: past MAX_BUILD_LOG_BYTES the oldest go, and build_log_cut is set.
CREATE TABLE build_log_chunks (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  deployment_id UUID NOT NULL REFERENCES deployments (id) ON DELETE CASCADE,
  text TEXT NOT NULL
);

CREATE INDEX build_log_chunks_deployment_id ON build_log_chunks (deployment_id, id);

ALTER TABLE deployments ADD COLUMN build_log_bytes BIGINT NOT NULL DEFAULT 0
  CHECK (build_log_bytes >= 0);

INSERT INTO build_log_chunks (deployment_id, text)
SELECT id, build_log FROM deployments WHERE build_log <> '' ORDER BY id;

UPDATE deployments SET build_log_bytes = octet_length(build_log) WHERE build_log <> '';

ALTER TABLE deployments DROP COLUMN build_log;
