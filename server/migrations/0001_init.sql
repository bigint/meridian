-- Meridian's database: everything the control plane knows, in Postgres.
-- Analytics (metrics, logs, requests) live in ClickHouse, not here.
--
-- Conventions, which every table follows and every query may rely on:
--
-- * Ids are UUIDv7s Postgres makes (uuidv7()), read as `uuid::Uuid`. Their
--   first bits are the time they were made, so ordering by id is ordering by
--   creation, and no id is ever reused for another row a client might still
--   name.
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
-- * Every foreign key is indexed and says what a delete does: CASCADE where
--   the row means nothing without its parent, SET NULL where it outlives it.
-- * Tables holding one row (the account, Cloudflare, the tunnel, retention)
--   have `id = 1`.

-- The account. secrets_key_check is a value sealed with
-- MERIDIAN_SECRETS_KEY when Meridian first starts with it, so a later start
-- with another key is refused instead of every secret quietly failing to
-- open.
CREATE TABLE account (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  location_name TEXT,
  latitude DOUBLE PRECISION CHECK (latitude BETWEEN -90 AND 90),
  longitude DOUBLE PRECISION CHECK (longitude BETWEEN -180 AND 180),
  secrets_key_check BYTEA,
  updated_at TIMESTAMPTZ NOT NULL
);

INSERT INTO account (id, updated_at) VALUES (1, date_trunc('second', now()));

CREATE TABLE users (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  name TEXT NOT NULL DEFAULT '',
  email_address TEXT NOT NULL UNIQUE CHECK (email_address = lower(btrim(email_address)) AND email_address <> ''),
  password_hash TEXT NOT NULL CHECK (password_hash LIKE '$argon2id$%'),
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

-- A session is a sign-in. The cookie carries a random token; only its digest
-- is kept, so a copy of the database signs nobody in.
CREATE TABLE sessions (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  token_digest BYTEA NOT NULL UNIQUE CHECK (octet_length(token_digest) = 32),
  created_at TIMESTAMPTZ NOT NULL,
  last_used_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX sessions_user_id ON sessions (user_id);
CREATE INDEX sessions_created_at ON sessions (created_at);
CREATE INDEX sessions_last_used_at ON sessions (last_used_at);

-- A server is a machine an agent reports from. A deleted server keeps its
-- row for history but gives up its node index, so a new server can take it.
--
-- * node_index: which container subnet the server's units run on.
--   former_node_index is the one a deleted server gave up: its machine,
--   joining again, gets it back while no other node holds it, so the units'
--   network on the machine stays on its subnet.
-- * Every server is on the tailnet: the others reach it at tailnet_name, its
--   MagicDNS name, and each node advertises its container subnet to the
--   tailnet as a subnet route (subnet_routed). tailscale_id is the Tailscale
--   node it joined from, which it proves it is the same machine with when it
--   joins again. Names come from the server itself, in its join or its next
--   report.
-- * node_seen_at: when the server's meridian-node last fetched its desired
--   state, kept at most every 15 seconds: a deployment waits only for the
--   nodes whose meridian-node is fetching, whatever their snapshots say. NULL
--   until it first does.
-- * collect_health: the agent's last collect report.
CREATE TABLE servers (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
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
  node_index BIGINT UNIQUE CHECK (node_index BETWEEN 1 AND 254),
  former_node_index BIGINT CHECK (former_node_index BETWEEN 1 AND 254),
  proxy_address TEXT,
  memory_free BIGINT CHECK (memory_free >= 0),
  collect_health JSONB CHECK (collect_health IS NULL OR jsonb_typeof(collect_health) = 'object'),
  tailnet_name TEXT,
  tailscale_id TEXT,
  tailnet_ip TEXT,
  subnet_routed BOOLEAN,
  node_seen_at TIMESTAMPTZ,
  deleted_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  CHECK (deleted_at IS NULL OR node_index IS NULL),
  CHECK (deleted_at IS NOT NULL OR former_node_index IS NULL)
);

CREATE INDEX servers_name ON servers (name, id);
CREATE INDEX servers_hostname ON servers (hostname);
CREATE UNIQUE INDEX servers_live_tailscale_id ON servers (tailscale_id)
  WHERE deleted_at IS NULL AND tailscale_id IS NOT NULL;

-- The bearer tokens agents report with. A fleet token may be bound to many
-- servers over time; a server's own token names it.
CREATE TABLE agent_tokens (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  server_id UUID REFERENCES servers (id) ON DELETE SET NULL,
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

-- One-use tokens a server joins with. Expired tokens are deleted as new ones
-- are made, by expires_at.
CREATE TABLE join_tokens (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  digest BYTEA NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
  roles JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(roles) = 'array'),
  expires_at TIMESTAMPTZ NOT NULL,
  used_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX join_tokens_expires_at ON join_tokens (expires_at);

-- Names of projects and services: lower case letters, digits and dashes,
-- starting with a letter, 1 to 31 long (service::valid_name).
CREATE TABLE projects (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  name TEXT NOT NULL UNIQUE CHECK (name ~ '^[a-z][a-z0-9-]{0,30}$'),
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

-- The nodes a project may use. A project with no rows may use every node.
CREATE TABLE project_nodes (
  project_id UUID NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  server_id UUID NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  PRIMARY KEY (project_id, server_id)
);

CREATE INDEX project_nodes_server_id ON project_nodes (server_id);

-- A service's settings are what runs; its draft is what the UI has changed
-- and not applied yet. Both are service::Settings as JSON. A service without
-- a volume runs on every node its project may use; one with a volume runs
-- on one of them, the node server_id pins it to.
CREATE TABLE services (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  project_id UUID NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (name ~ '^[a-z][a-z0-9-]{0,30}$'),
  settings JSONB NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
  draft JSONB CHECK (draft IS NULL OR jsonb_typeof(draft) = 'object'),
  server_id UUID REFERENCES servers (id) ON DELETE SET NULL,
  last_head TEXT,
  auto_deploy_paused_at TIMESTAMPTZ,
  variables_changed_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  UNIQUE (project_id, name)
);

CREATE INDEX services_server_id ON services (server_id);

-- Services deleted when they had a volume, or had had one: every node
-- deletes their volumes, data and all. Kept for 30 days, so a node that was
-- down at the time still hears of it.
CREATE TABLE deleted_services (
  service_id UUID PRIMARY KEY,
  deleted_at TIMESTAMPTZ NOT NULL
);

-- A service's variables, each sealed for its service and name.
CREATE TABLE variables (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  service_id UUID NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (name ~ '^[A-Za-z_][A-Za-z0-9_]*$'),
  value BYTEA NOT NULL CHECK (octet_length(value) >= 28),
  updated_at TIMESTAMPTZ NOT NULL,
  UNIQUE (service_id, name)
);

-- The credentials an image service's image is pulled with from a private
-- registry: Meridian reads the tag's digest with them, and every node pulls
-- with them. The password, or token, is sealed for its service; the API
-- never answers with it. They belong to one registry: the host, and port,
-- they were given for, in lower case, Docker Hub by any of its names as
-- docker.io. They sign in only to an image on that registry; an image on
-- another is pulled without them, so a switch to another registry never
-- hands them to it.
CREATE TABLE registry_credentials (
  service_id UUID PRIMARY KEY REFERENCES services (id) ON DELETE CASCADE,
  username TEXT NOT NULL CHECK (username <> ''),
  password BYTEA NOT NULL CHECK (octet_length(password) >= 28),
  registry TEXT NOT NULL CHECK (registry <> ''),
  updated_at TIMESTAMPTZ NOT NULL
);

-- A deployment is one image of a service on its way to running, and its
-- record afterwards. It keeps the settings and the variables it was made
-- with, so a rollback runs exactly what ran before.
--
-- A builder's registry keeps only the images Meridian may still deploy.
-- image_removed_at: when Meridian gave a deployment's image up, handing it to
-- its builder to delete; from then on it no longer deploys. Set on every
-- deployment with that image, a rollback's or a redeploy's included.
-- image_pruned_at: when the builder said the image is gone from its registry.
CREATE TABLE deployments (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  service_id UUID NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  actor_id UUID REFERENCES users (id) ON DELETE SET NULL,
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
  builder_id UUID REFERENCES servers (id) ON DELETE SET NULL,
  image_removed_at TIMESTAMPTZ,
  image_pruned_at TIMESTAMPTZ,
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
-- not a foreign key, so the trail outlives what it describes. Events are
-- filtered by an ILIKE prefix of action, which a btree can't serve, so
-- action has no index.
CREATE TABLE events (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  actor_id UUID REFERENCES users (id) ON DELETE SET NULL,
  action TEXT NOT NULL,
  subject_type TEXT CHECK (
    subject_type IN ('Account', 'AgentToken', 'Project', 'Server', 'Service', 'User')
  ),
  subject_id UUID,
  details JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(details) = 'object'),
  created_at TIMESTAMPTZ NOT NULL,
  CHECK ((subject_type IS NULL) = (subject_id IS NULL))
);

CREATE INDEX events_created_at ON events (created_at, id);
CREATE INDEX events_subject ON events (subject_type, subject_id);
CREATE INDEX events_actor_id ON events (actor_id);

-- What each server reports running: one row per container. The deployment
-- is the server's word and may name one since deleted, so it is no key.
CREATE TABLE placements (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  server_id UUID NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  service_id UUID REFERENCES services (id) ON DELETE SET NULL,
  deployment_id UUID,
  container_id TEXT NOT NULL,
  name TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'app' CHECK (kind IN ('app', 'proxy')),
  service TEXT,
  image TEXT,
  version TEXT,
  state TEXT,
  health TEXT,
  started_at TIMESTAMPTZ,
  UNIQUE (server_id, container_id)
);

CREATE INDEX placements_service_id ON placements (service_id, id);
CREATE INDEX placements_server_kind ON placements (server_id, kind, service);
CREATE INDEX placements_kind_server ON placements (kind, server_id, id);
CREATE INDEX placements_state_server ON placements (state, server_id);

-- How each node's units went, by unit key, as the node last reported.
-- address: the container serving the unit, on its node's container subnet;
-- NULL while none does, or when the node named another address.
-- reported_at: when Meridian last took the node's report of the unit, on
-- its own clock. A node reports as it starts applying a unit, and one
-- unit's apply takes at most UNIT_TIMEOUT, so a unit still applying long
-- after it was reported was cut short: the node no longer counts as busy on
-- it.
CREATE TABLE unit_reports (
  server_id UUID NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  unit_key TEXT NOT NULL,
  deployment_id UUID NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('applying', 'succeeded', 'failed', 'removed')),
  error TEXT,
  address TEXT,
  reported_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (server_id, unit_key)
);

CREATE INDEX unit_reports_status ON unit_reports (status, server_id);
CREATE INDEX unit_reports_deployment_id ON unit_reports (deployment_id);

-- Meridian's own secrets, each sealed for its name.
CREATE TABLE global_secrets (
  name TEXT PRIMARY KEY CHECK (name IN ('github_token', 'cloudflare_api_token')),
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

-- The tunnel connectors each node last reported running: Cloudflare's
-- client id for each (the connector id its cloudflared run made) and the
-- SHA-256 of the token it runs. The reconciler tells whose each of the
-- tunnel's connectors is, and whether it runs the tunnel's token now, by
-- these.
CREATE TABLE tunnel_connectors (
  client_id TEXT PRIMARY KEY,
  server_id UUID NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL
);

CREATE INDEX tunnel_connectors_server_id ON tunnel_connectors (server_id);

-- When Meridian last took each node's connectors, on its own clock. A node
-- looks at its connectors just before each report, and reports them at
-- least every minute between deploys, so the reconciler hangs up a
-- connector no node reports only once every live node has reported since
-- it found it: a node's new connector waits for that node, however busy or
-- cut off it is.
CREATE TABLE tunnel_reports (
  server_id UUID PRIMARY KEY REFERENCES servers (id) ON DELETE CASCADE,
  reported_at TIMESTAMPTZ NOT NULL
);

-- The DNS records Meridian made, so it changes and removes only its own.
CREATE TABLE dns_records (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  zone_id TEXT NOT NULL,
  name TEXT NOT NULL,
  record_id TEXT NOT NULL,
  content TEXT NOT NULL,
  service_id UUID REFERENCES services (id) ON DELETE SET NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  UNIQUE (zone_id, name)
);

CREATE INDEX dns_records_service_id ON dns_records (service_id);
CREATE INDEX dns_records_name ON dns_records (name);

-- The public domains a service answers on.
CREATE TABLE service_domains (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  service_id UUID NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  name TEXT NOT NULL UNIQUE CHECK (name = lower(name) AND name <> ''),
  created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX service_domains_service_id ON service_domains (service_id, id);

-- How long ClickHouse keeps history. ClickHouse itself comes from the
-- environment the installer writes (MERIDIAN_CLICKHOUSE_*), never from here.
CREATE TABLE retention (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  event_days BIGINT NOT NULL DEFAULT 14 CHECK (event_days > 0),
  metrics_days BIGINT NOT NULL DEFAULT 90 CHECK (metrics_days > 0),
  updated_at TIMESTAMPTZ NOT NULL
);

INSERT INTO retention (id, updated_at) VALUES (1, date_trunc('second', now()));
