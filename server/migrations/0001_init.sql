-- Meridian's database: everything the control plane knows, in Postgres.
-- Analytics (metrics, logs, requests) live in ClickHouse, not here.
--
-- Conventions, which every table follows and every query may rely on:
--
-- * Times are TIMESTAMPTZ, read and bound as `time::OffsetDateTime`, in UTC
--   and whole seconds (`store::now`).
-- * JSON is JSONB of a stated shape (object or array), checked with
--   jsonb_typeof. Read and write it through `sqlx::types::Json<T>`
--   (`settings AS "settings: Json<Settings>"`).
-- * Integers are BIGINT, read as `i64`; booleans are BOOLEAN.
-- * Secrets are BYTEA sealed by the vault: a 12-byte nonce, then AES-256-GCM
--   ciphertext with its 16-byte tag, so at least 28 bytes.
-- * Digests of bearer tokens are 32-byte SHA-256 BYTEA; tokens are never
--   stored.
-- * Ids are BIGINT identities, so a deleted id is never reused for another
--   row a client might still name.
-- * Every foreign key is indexed and says what a delete does: CASCADE where
--   the row means nothing without its parent, SET NULL where it outlives it.
-- * Tables holding one row (the account, Cloudflare, the tunnel,
--   observability) have `id = 1`.

CREATE TABLE account (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  location_name TEXT,
  latitude DOUBLE PRECISION CHECK (latitude BETWEEN -90 AND 90),
  longitude DOUBLE PRECISION CHECK (longitude BETWEEN -180 AND 180),
  updated_at TIMESTAMPTZ NOT NULL
);

INSERT INTO account (id, updated_at) VALUES (1, date_trunc('second', now()));

CREATE TABLE users (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name TEXT NOT NULL DEFAULT '',
  email_address TEXT NOT NULL UNIQUE CHECK (email_address = lower(btrim(email_address)) AND email_address <> ''),
  password_hash TEXT NOT NULL CHECK (password_hash LIKE '$argon2id$%'),
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

-- A session is a sign-in. The cookie carries a random token; only its digest
-- is kept, so a copy of the database signs nobody in.
CREATE TABLE sessions (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  token_digest BYTEA NOT NULL UNIQUE CHECK (octet_length(token_digest) = 32),
  created_at TIMESTAMPTZ NOT NULL,
  last_used_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX sessions_user_id ON sessions (user_id);
CREATE INDEX sessions_created_at ON sessions (created_at);
CREATE INDEX sessions_last_used_at ON sessions (last_used_at);

-- A server is a machine an agent reports from, joined to the mesh or not.
-- A deleted server keeps its row for history but gives up its mesh and node
-- indexes, so a new server can take them.
CREATE TABLE servers (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  machine_id TEXT UNIQUE,
  name TEXT NOT NULL,
  hostname TEXT NOT NULL,
  labels JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(labels) = 'object'),
  latitude DOUBLE PRECISION CHECK (latitude BETWEEN -90 AND 90),
  longitude DOUBLE PRECISION CHECK (longitude BETWEEN -180 AND 180),
  agent_version TEXT,
  interval_seconds BIGINT CHECK (interval_seconds > 0),
  last_seen_at TIMESTAMPTZ,
  roles JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(roles) = 'array'),
  public_ip TEXT,
  mesh_index BIGINT UNIQUE CHECK (mesh_index BETWEEN 1 AND 65534),
  node_index BIGINT UNIQUE CHECK (node_index BETWEEN 1 AND 254),
  wg_public_key TEXT,
  torii_address TEXT,
  memory_free BIGINT CHECK (memory_free >= 0),
  collect_health TEXT CHECK (collect_health IS NULL OR collect_health::jsonb IS NOT NULL),
  collect_reported_at TIMESTAMPTZ,
  deleted_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  CHECK (deleted_at IS NULL OR (mesh_index IS NULL AND node_index IS NULL))
);

CREATE INDEX servers_name ON servers (name, id);
CREATE INDEX servers_hostname ON servers (hostname);
CREATE INDEX servers_last_seen_at ON servers (last_seen_at);

-- The bearer tokens agents report with. A fleet token may be bound to many
-- servers over time; a server's own token names it.
CREATE TABLE agent_tokens (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  server_id BIGINT REFERENCES servers (id) ON DELETE SET NULL,
  label TEXT NOT NULL,
  digest BYTEA NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
  fleet BOOLEAN NOT NULL DEFAULT false,
  last_used_at TIMESTAMPTZ,
  revoked_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX agent_tokens_server_id ON agent_tokens (server_id);
CREATE INDEX agent_tokens_listing ON agent_tokens ((revoked_at IS NOT NULL), revoked_at DESC, created_at DESC, id DESC);

-- One-use tokens a server joins the mesh with.
CREATE TABLE join_tokens (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  digest BYTEA NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
  roles JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(roles) = 'array'),
  expires_at TIMESTAMPTZ NOT NULL,
  used_at TIMESTAMPTZ,
  server_id BIGINT REFERENCES servers (id) ON DELETE SET NULL,
  created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX join_tokens_server_id ON join_tokens (server_id);
CREATE INDEX join_tokens_expires_at ON join_tokens (expires_at);

-- Names of projects and services: lower case letters, digits and dashes,
-- starting with a letter, 1 to 31 long (service::valid_name).
CREATE TABLE projects (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name TEXT NOT NULL UNIQUE CHECK (name ~ '^[a-z][a-z0-9-]{0,30}$'),
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

-- A service's settings are what runs; its draft is what the UI has changed
-- and not applied yet. Both are service::Settings as JSON.
CREATE TABLE services (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id BIGINT NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (name ~ '^[a-z][a-z0-9-]{0,30}$'),
  settings JSONB NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
  draft JSONB CHECK (draft IS NULL OR jsonb_typeof(draft) = 'object'),
  server_id BIGINT REFERENCES servers (id) ON DELETE SET NULL,
  last_head TEXT,
  auto_deploy_paused_at TIMESTAMPTZ,
  variables_changed_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  UNIQUE (project_id, name)
);

CREATE INDEX services_server_id ON services (server_id);

-- A service's variables, each sealed for its service and name.
CREATE TABLE variables (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  service_id BIGINT NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (name ~ '^[A-Za-z_][A-Za-z0-9_]*$'),
  value BYTEA NOT NULL CHECK (octet_length(value) >= 28),
  updated_at TIMESTAMPTZ NOT NULL,
  UNIQUE (service_id, name)
);

-- A deployment is one image of a service on its way to running, and its
-- record afterwards. It keeps the settings and the variables it was made
-- with, so a rollback runs exactly what ran before.
CREATE TABLE deployments (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  service_id BIGINT NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  actor_id BIGINT REFERENCES users (id) ON DELETE SET NULL,
  kind TEXT NOT NULL CHECK (kind IN ('push', 'manual', 'rollback', 'redeploy')),
  commit_sha TEXT NOT NULL DEFAULT '',
  commit_message TEXT NOT NULL DEFAULT '',
  image TEXT NOT NULL DEFAULT '',
  settings JSONB NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
  variables BYTEA CHECK (variables IS NULL OR octet_length(variables) >= 28),
  status TEXT NOT NULL DEFAULT 'queued' CHECK (
    status IN ('queued', 'building', 'deploying', 'active', 'failed', 'cancelled', 'removed')
  ),
  error TEXT,
  build_log TEXT NOT NULL DEFAULT '',
  build_log_cut BOOLEAN NOT NULL DEFAULT false,
  builder_id BIGINT REFERENCES servers (id) ON DELETE SET NULL,
  created_at TIMESTAMPTZ NOT NULL,
  started_at TIMESTAMPTZ,
  finished_at TIMESTAMPTZ,
  heard_at TIMESTAMPTZ
);

CREATE INDEX deployments_service_id ON deployments (service_id, id);
CREATE INDEX deployments_service_status ON deployments (service_id, status, id);
CREATE INDEX deployments_status_created_at ON deployments (status, created_at, id);
CREATE INDEX deployments_status_finished_at ON deployments (status, finished_at);
CREATE INDEX deployments_actor_id ON deployments (actor_id);
CREATE INDEX deployments_builder_id ON deployments (builder_id);

-- The audit trail: one row per change. A subject is named by type and id,
-- not a foreign key, so the trail outlives what it describes.
CREATE TABLE events (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  actor_id BIGINT REFERENCES users (id) ON DELETE SET NULL,
  action TEXT NOT NULL,
  subject_type TEXT CHECK (
    subject_type IN ('Account', 'AgentToken', 'Project', 'Server', 'Service', 'User')
  ),
  subject_id BIGINT,
  details JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(details) = 'object'),
  created_at TIMESTAMPTZ NOT NULL,
  CHECK ((subject_type IS NULL) = (subject_id IS NULL))
);

CREATE INDEX events_created_at ON events (created_at, id);
CREATE INDEX events_subject ON events (subject_type, subject_id);
CREATE INDEX events_actor_id ON events (actor_id);
CREATE INDEX events_action ON events (action);

-- What each server reports running: one row per container. The deployment
-- is the server's word and may name one since deleted, so it is no key.
CREATE TABLE placements (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  server_id BIGINT NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  service_id BIGINT REFERENCES services (id) ON DELETE SET NULL,
  deployment_id BIGINT,
  container_id TEXT NOT NULL,
  name TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'app' CHECK (kind IN ('app', 'proxy')),
  service TEXT,
  role TEXT,
  image TEXT,
  version TEXT,
  state TEXT,
  health TEXT,
  started_at TIMESTAMPTZ,
  UNIQUE (server_id, container_id)
);

CREATE INDEX placements_service_id ON placements (service_id, id);
CREATE INDEX placements_server_kind ON placements (server_id, kind, service, role);
CREATE INDEX placements_kind_server ON placements (kind, server_id, id);
CREATE INDEX placements_state_server ON placements (state, server_id);

-- How each node's units went, by unit key, as the node last reported.
CREATE TABLE unit_reports (
  server_id BIGINT NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  unit_key TEXT NOT NULL,
  deployment_id BIGINT NOT NULL,
  fingerprint TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('applying', 'succeeded', 'failed', 'removed')),
  error TEXT,
  PRIMARY KEY (server_id, unit_key)
);

CREATE INDEX unit_reports_status ON unit_reports (status, server_id);
CREATE INDEX unit_reports_deployment_id ON unit_reports (deployment_id);

-- Meridian's own secrets, each sealed for its name.
CREATE TABLE global_secrets (
  name TEXT PRIMARY KEY CHECK (name IN ('github_token', 'cloudflare_api_token', 'clickhouse_password')),
  value BYTEA NOT NULL CHECK (octet_length(value) >= 28),
  updated_at TIMESTAMPTZ NOT NULL
);

-- The Cloudflare account the API token works in.
CREATE TABLE cloudflare (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  account_id TEXT NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

-- The one Cloudflare tunnel every node's connector serves. Its status is
-- Cloudflare's word, kept as given.
CREATE TABLE tunnel (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  account_id TEXT NOT NULL,
  name TEXT NOT NULL,
  tunnel_id TEXT,
  token BYTEA CHECK (token IS NULL OR octet_length(token) >= 28),
  status TEXT,
  connections BIGINT NOT NULL DEFAULT 0 CHECK (connections >= 0),
  error TEXT,
  checked_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  CHECK (token IS NULL OR tunnel_id IS NOT NULL)
);

-- The DNS records Meridian made, so it changes and removes only its own.
CREATE TABLE dns_records (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  zone_id TEXT NOT NULL,
  name TEXT NOT NULL,
  record_id TEXT NOT NULL,
  content TEXT NOT NULL,
  service_id BIGINT REFERENCES services (id) ON DELETE SET NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  UNIQUE (zone_id, name)
);

CREATE INDEX dns_records_service_id ON dns_records (service_id);
CREATE INDEX dns_records_name ON dns_records (name);

-- The public domains a service answers on.
CREATE TABLE service_domains (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  service_id BIGINT NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  name TEXT NOT NULL UNIQUE CHECK (name = lower(name) AND name <> ''),
  created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX service_domains_service_id ON service_domains (service_id, id);

-- History: how long ClickHouse keeps data, and the ClickHouse Meridian was
-- given. Its password is the global secret clickhouse_password.
CREATE TABLE observability (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  event_days BIGINT NOT NULL DEFAULT 14 CHECK (event_days > 0),
  metrics_days BIGINT NOT NULL DEFAULT 90 CHECK (metrics_days > 0),
  clickhouse_url TEXT,
  clickhouse_user TEXT,
  clickhouse_database TEXT,
  connected_at TIMESTAMPTZ,
  updated_at TIMESTAMPTZ NOT NULL
);

INSERT INTO observability (id, updated_at) VALUES (1, date_trunc('second', now()));
