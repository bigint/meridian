-- Meridian's database: everything the control plane knows, in one SQLite file.
--
-- Conventions, which every table follows and every query may rely on:
--
-- * Times are INTEGER Unix seconds in UTC, declared DATETIME. The declared
--   type makes sqlx's macros read them as `time::OffsetDateTime` (it decodes
--   an integer as Unix seconds); a write binds `t.unix_timestamp()`, never the
--   OffsetDateTime itself, which sqlx would encode as text. A CHECK on each
--   time column refuses text, so a wrong bind fails loudly instead of breaking
--   comparisons. Integers compare and subtract in SQL as times should.
-- * JSON is TEXT holding valid JSON of a stated shape (object or array),
--   checked with json_valid and json_type. Read and write it through
--   `sqlx::types::Json<T>` (`settings AS "settings: Json<Settings>"`).
-- * Booleans are BOOLEAN, 0 or 1, read as `bool`.
-- * Secrets are BLOBs sealed by the vault: a 12-byte nonce, then AES-256-GCM
--   ciphertext with its 16-byte tag, so at least 28 bytes.
-- * Digests of bearer tokens are 32-byte SHA-256 BLOBs; tokens are never
--   stored.
-- * Ids are INTEGER PRIMARY KEY AUTOINCREMENT, so a deleted id is never
--   reused for another row a client might still name.
-- * Every foreign key is indexed and says what a delete does: CASCADE where
--   the row means nothing without its parent, SET NULL where it outlives it.
-- * Tables holding one row (the account, Cloudflare, the tunnel,
--   observability) have `id = 1`.

CREATE TABLE account (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  location_name TEXT,
  latitude REAL CHECK (latitude BETWEEN -90 AND 90),
  longitude REAL CHECK (longitude BETWEEN -180 AND 180),
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer')
);

INSERT INTO account (id, updated_at) VALUES (1, unixepoch());

CREATE TABLE users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL DEFAULT '',
  email_address TEXT NOT NULL UNIQUE CHECK (email_address = lower(trim(email_address)) AND email_address <> ''),
  password_hash TEXT NOT NULL CHECK (password_hash LIKE '$argon2id$%'),
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer'),
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer')
);

-- A session is a sign-in. The cookie carries a random token; only its digest
-- is kept, so a copy of the database signs nobody in.
CREATE TABLE sessions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  token_digest BLOB NOT NULL UNIQUE CHECK (length(token_digest) = 32),
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer'),
  last_used_at DATETIME NOT NULL CHECK (typeof(last_used_at) = 'integer')
);

CREATE INDEX sessions_user_id ON sessions (user_id);
CREATE INDEX sessions_created_at ON sessions (created_at);
CREATE INDEX sessions_last_used_at ON sessions (last_used_at);

-- A server is a machine an agent reports from, joined to the mesh or not.
-- A deleted server keeps its row for history but gives up its mesh and node
-- indexes, so a new server can take them.
CREATE TABLE servers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  machine_id TEXT UNIQUE,
  name TEXT NOT NULL,
  hostname TEXT NOT NULL,
  labels TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(labels) AND json_type(labels) = 'object'),
  latitude REAL CHECK (latitude BETWEEN -90 AND 90),
  longitude REAL CHECK (longitude BETWEEN -180 AND 180),
  agent_version TEXT,
  interval_seconds INTEGER CHECK (interval_seconds > 0),
  last_seen_at DATETIME CHECK (typeof(last_seen_at) IN ('integer', 'null')),
  roles TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(roles) AND json_type(roles) = 'array'),
  public_ip TEXT,
  mesh_index INTEGER UNIQUE CHECK (mesh_index BETWEEN 1 AND 65534),
  node_index INTEGER UNIQUE CHECK (node_index BETWEEN 1 AND 254),
  wg_public_key TEXT,
  torii_address TEXT,
  memory_free INTEGER CHECK (memory_free >= 0),
  collect_health TEXT CHECK (collect_health IS NULL OR json_valid(collect_health)),
  collect_reported_at DATETIME CHECK (typeof(collect_reported_at) IN ('integer', 'null')),
  deleted_at DATETIME CHECK (typeof(deleted_at) IN ('integer', 'null')),
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer'),
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer'),
  CHECK (deleted_at IS NULL OR (mesh_index IS NULL AND node_index IS NULL))
);

CREATE INDEX servers_name ON servers (name, id);
CREATE INDEX servers_hostname ON servers (hostname);
CREATE INDEX servers_last_seen_at ON servers (last_seen_at);

-- The bearer tokens agents report with. A fleet token may be bound to many
-- servers over time; a server's own token names it.
CREATE TABLE agent_tokens (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  server_id INTEGER REFERENCES servers (id) ON DELETE SET NULL,
  label TEXT NOT NULL,
  digest BLOB NOT NULL UNIQUE CHECK (length(digest) = 32),
  fleet BOOLEAN NOT NULL DEFAULT 0 CHECK (fleet IN (0, 1)),
  last_used_at DATETIME CHECK (typeof(last_used_at) IN ('integer', 'null')),
  revoked_at DATETIME CHECK (typeof(revoked_at) IN ('integer', 'null')),
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer'),
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer')
);

CREATE INDEX agent_tokens_server_id ON agent_tokens (server_id);
CREATE INDEX agent_tokens_listing ON agent_tokens (revoked_at IS NOT NULL, revoked_at DESC, created_at DESC, id DESC);

-- One-use tokens a server joins the mesh with.
CREATE TABLE join_tokens (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  digest BLOB NOT NULL UNIQUE CHECK (length(digest) = 32),
  roles TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(roles) AND json_type(roles) = 'array'),
  expires_at DATETIME NOT NULL CHECK (typeof(expires_at) = 'integer'),
  used_at DATETIME CHECK (typeof(used_at) IN ('integer', 'null')),
  server_id INTEGER REFERENCES servers (id) ON DELETE SET NULL,
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer')
);

CREATE INDEX join_tokens_server_id ON join_tokens (server_id);
CREATE INDEX join_tokens_expires_at ON join_tokens (expires_at);

-- Names of projects and services: lower case letters, digits and dashes,
-- starting with a letter, 1 to 31 long (service::valid_name).
CREATE TABLE projects (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL UNIQUE CHECK (
    length(name) BETWEEN 1 AND 31 AND name GLOB '[a-z]*' AND name NOT GLOB '*[^a-z0-9-]*'
  ),
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer'),
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer')
);

-- A service's settings are what runs; its draft is what the UI has changed
-- and not applied yet. Both are service::Settings as JSON.
CREATE TABLE services (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (
    length(name) BETWEEN 1 AND 31 AND name GLOB '[a-z]*' AND name NOT GLOB '*[^a-z0-9-]*'
  ),
  settings TEXT NOT NULL CHECK (json_valid(settings) AND json_type(settings) = 'object'),
  draft TEXT CHECK (draft IS NULL OR (json_valid(draft) AND json_type(draft) = 'object')),
  server_id INTEGER REFERENCES servers (id) ON DELETE SET NULL,
  last_head TEXT,
  auto_deploy_paused_at DATETIME CHECK (typeof(auto_deploy_paused_at) IN ('integer', 'null')),
  variables_changed_at DATETIME CHECK (typeof(variables_changed_at) IN ('integer', 'null')),
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer'),
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer'),
  UNIQUE (project_id, name)
);

CREATE INDEX services_server_id ON services (server_id);
CREATE INDEX services_source ON services (
  json_extract(settings, '$.source.repo'), json_extract(settings, '$.source.branch')
);

-- A service's variables, each sealed for its service and name.
CREATE TABLE variables (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  service_id INTEGER NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (
    length(name) >= 1 AND name GLOB '[A-Za-z_]*' AND name NOT GLOB '*[^A-Za-z0-9_]*'
  ),
  value BLOB NOT NULL CHECK (length(value) >= 28),
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer'),
  UNIQUE (service_id, name)
);

-- A deployment is one image of a service on its way to running, and its
-- record afterwards. It keeps the settings and the variables it was made
-- with, so a rollback runs exactly what ran before.
CREATE TABLE deployments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  service_id INTEGER NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  actor_id INTEGER REFERENCES users (id) ON DELETE SET NULL,
  kind TEXT NOT NULL CHECK (kind IN ('push', 'manual', 'rollback', 'redeploy')),
  commit_sha TEXT NOT NULL DEFAULT '',
  commit_message TEXT NOT NULL DEFAULT '',
  image TEXT NOT NULL DEFAULT '',
  settings TEXT NOT NULL CHECK (json_valid(settings) AND json_type(settings) = 'object'),
  variables BLOB CHECK (variables IS NULL OR length(variables) >= 28),
  status TEXT NOT NULL DEFAULT 'queued' CHECK (
    status IN ('queued', 'building', 'deploying', 'active', 'failed', 'cancelled', 'removed')
  ),
  error TEXT,
  build_log TEXT NOT NULL DEFAULT '',
  build_log_cut BOOLEAN NOT NULL DEFAULT 0 CHECK (build_log_cut IN (0, 1)),
  builder_id INTEGER REFERENCES servers (id) ON DELETE SET NULL,
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer'),
  started_at DATETIME CHECK (typeof(started_at) IN ('integer', 'null')),
  finished_at DATETIME CHECK (typeof(finished_at) IN ('integer', 'null')),
  heard_at DATETIME CHECK (typeof(heard_at) IN ('integer', 'null'))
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
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  actor_id INTEGER REFERENCES users (id) ON DELETE SET NULL,
  action TEXT NOT NULL,
  subject_type TEXT CHECK (
    subject_type IN ('Account', 'AgentToken', 'Project', 'Server', 'Service', 'User')
  ),
  subject_id INTEGER,
  details TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(details) AND json_type(details) = 'object'),
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer'),
  CHECK ((subject_type IS NULL) = (subject_id IS NULL))
);

CREATE INDEX events_created_at ON events (created_at, id);
CREATE INDEX events_subject ON events (subject_type, subject_id);
CREATE INDEX events_actor_id ON events (actor_id);
CREATE INDEX events_action ON events (action);

-- What each server reports running: one row per container. The deployment
-- is the server's word and may name one since deleted, so it is no key.
CREATE TABLE placements (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  server_id INTEGER NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  service_id INTEGER REFERENCES services (id) ON DELETE SET NULL,
  deployment_id INTEGER,
  container_id TEXT NOT NULL,
  name TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'app' CHECK (kind IN ('app', 'proxy')),
  service TEXT,
  role TEXT,
  image TEXT,
  version TEXT,
  state TEXT,
  health TEXT,
  started_at DATETIME CHECK (typeof(started_at) IN ('integer', 'null')),
  UNIQUE (server_id, container_id)
);

CREATE INDEX placements_service_id ON placements (service_id, id);
CREATE INDEX placements_server_kind ON placements (server_id, kind, service, role);
CREATE INDEX placements_kind_server ON placements (kind, server_id, id);
CREATE INDEX placements_state_server ON placements (state, server_id);

-- How each node's units went, by unit key, as the node last reported.
CREATE TABLE unit_reports (
  server_id INTEGER NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  unit_key TEXT NOT NULL,
  deployment_id INTEGER NOT NULL,
  fingerprint TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('applying', 'succeeded', 'failed', 'removed')),
  error TEXT,
  PRIMARY KEY (server_id, unit_key)
) WITHOUT ROWID;

CREATE INDEX unit_reports_status ON unit_reports (status, server_id);
CREATE INDEX unit_reports_deployment_id ON unit_reports (deployment_id);

-- Meridian's own secrets, each sealed for its name.
CREATE TABLE global_secrets (
  name TEXT PRIMARY KEY CHECK (name IN ('github_token', 'cloudflare_api_token', 'clickhouse_password')),
  value BLOB NOT NULL CHECK (length(value) >= 28),
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer')
) WITHOUT ROWID;

-- The Cloudflare account the API token works in.
CREATE TABLE cloudflare (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  account_id TEXT NOT NULL,
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer')
);

-- The one Cloudflare tunnel every node's connector serves. Its status is
-- Cloudflare's word, kept as given.
CREATE TABLE tunnel (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  account_id TEXT NOT NULL,
  name TEXT NOT NULL,
  tunnel_id TEXT,
  token BLOB CHECK (token IS NULL OR length(token) >= 28),
  status TEXT,
  connections INTEGER NOT NULL DEFAULT 0 CHECK (connections >= 0),
  error TEXT,
  checked_at DATETIME CHECK (typeof(checked_at) IN ('integer', 'null')),
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer'),
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer'),
  CHECK (token IS NULL OR tunnel_id IS NOT NULL)
);

-- The DNS records Meridian made, so it changes and removes only its own.
CREATE TABLE dns_records (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  zone_id TEXT NOT NULL,
  name TEXT NOT NULL,
  record_id TEXT NOT NULL,
  content TEXT NOT NULL,
  service_id INTEGER REFERENCES services (id) ON DELETE SET NULL,
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer'),
  UNIQUE (zone_id, name)
);

CREATE INDEX dns_records_service_id ON dns_records (service_id);
CREATE INDEX dns_records_name ON dns_records (name);

-- The public domains a service answers on.
CREATE TABLE service_domains (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  service_id INTEGER NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  name TEXT NOT NULL UNIQUE CHECK (name = lower(name) AND name <> ''),
  created_at DATETIME NOT NULL CHECK (typeof(created_at) = 'integer')
);

CREATE INDEX service_domains_service_id ON service_domains (service_id, id);

-- History: how long ClickHouse keeps data, and the ClickHouse Meridian was
-- given. Its password is the global secret clickhouse_password.
CREATE TABLE observability (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  event_days INTEGER NOT NULL DEFAULT 14 CHECK (event_days > 0),
  metrics_days INTEGER NOT NULL DEFAULT 90 CHECK (metrics_days > 0),
  clickhouse_url TEXT,
  clickhouse_user TEXT,
  clickhouse_database TEXT,
  connected_at DATETIME CHECK (typeof(connected_at) IN ('integer', 'null')),
  updated_at DATETIME NOT NULL CHECK (typeof(updated_at) = 'integer')
);

INSERT INTO observability (id, updated_at) VALUES (1, unixepoch());
