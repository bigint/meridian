-- Meridian's schema: the database is the record. A project holds services; a
-- service's settings are one JSON document, with a staged draft beside it; a
-- deployment snapshots the image, the settings and the sealed variables.
-- Times are UTC text, to the microsecond (store.Layout).

-- One row: where Meridian itself is, drawn as the hub on the fleet map.
CREATE TABLE accounts (
  id integer PRIMARY KEY AUTOINCREMENT,
  location_name text,
  latitude real,
  longitude real,
  created_at datetime NOT NULL,
  updated_at datetime NOT NULL
);

-- Meridian is for one person: the user made at setup is the only one.
CREATE TABLE users (
  id integer PRIMARY KEY AUTOINCREMENT,
  name text,
  email_address text NOT NULL UNIQUE,
  password_digest text NOT NULL,
  created_at datetime NOT NULL,
  updated_at datetime NOT NULL
);

CREATE TABLE sessions (
  id integer PRIMARY KEY AUTOINCREMENT,
  user_id integer NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  created_at datetime NOT NULL,
  updated_at datetime NOT NULL
);
CREATE INDEX sessions_user_id ON sessions (user_id);

-- roles is a subset of ["control","builder","node"]. mesh_index numbers every
-- server on the mesh; node_index numbers nodes, for their container subnet.
-- memory_free is bytes of memory free at the last snapshot that said, for
-- placement.
CREATE TABLE servers (
  id integer PRIMARY KEY AUTOINCREMENT,
  machine_id text UNIQUE,
  name text NOT NULL,
  hostname text NOT NULL,
  labels json NOT NULL DEFAULT '{}',
  latitude real,
  longitude real,
  agent_version text,
  interval_seconds integer,
  last_seen_at datetime,
  roles json NOT NULL DEFAULT '[]',
  public_ip text,
  mesh_index integer UNIQUE,
  node_index integer UNIQUE,
  wg_public_key text,
  memory_free integer,
  deleted_at datetime,
  created_at datetime NOT NULL,
  updated_at datetime NOT NULL
);
CREATE INDEX servers_name ON servers (name);
CREATE INDEX servers_hostname ON servers (hostname);

-- Only a token's digest is kept. A fleet token may report for any server;
-- any other only for its own.
CREATE TABLE agent_tokens (
  id integer PRIMARY KEY AUTOINCREMENT,
  server_id integer REFERENCES servers (id),
  label text NOT NULL,
  digest text NOT NULL UNIQUE,
  fleet boolean NOT NULL DEFAULT FALSE,
  last_used_at datetime,
  revoked_at datetime,
  created_at datetime NOT NULL,
  updated_at datetime NOT NULL
);
CREATE INDEX agent_tokens_server_id ON agent_tokens (server_id);

-- A single-use token a new server joins with. Only the digest is kept.
CREATE TABLE join_tokens (
  id integer PRIMARY KEY AUTOINCREMENT,
  digest text NOT NULL UNIQUE,
  roles json NOT NULL DEFAULT '[]',
  expires_at datetime NOT NULL,
  used_at datetime,
  server_id integer REFERENCES servers (id) ON DELETE SET NULL,
  created_at datetime NOT NULL
);

CREATE TABLE projects (
  id integer PRIMARY KEY AUTOINCREMENT,
  name text NOT NULL UNIQUE,
  created_at datetime NOT NULL,
  updated_at datetime NOT NULL
);

-- settings is service.Settings as JSON; draft the staged one, NULL when none.
-- server_id is the node the service is placed on. last_head is the newest
-- commit of the branch Meridian has seen.
CREATE TABLE services (
  id integer PRIMARY KEY AUTOINCREMENT,
  project_id integer NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  name text NOT NULL,
  settings json NOT NULL,
  draft json,
  server_id integer REFERENCES servers (id) ON DELETE SET NULL,
  domain text,
  auto_deploy_paused_at datetime,
  variables_changed_at datetime,
  last_head text,
  created_at datetime NOT NULL,
  updated_at datetime NOT NULL,
  UNIQUE (project_id, name)
);

-- A service's variables, each sealed on its own.
CREATE TABLE variables (
  id integer PRIMARY KEY AUTOINCREMENT,
  service_id integer NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  name text NOT NULL,
  nonce blob NOT NULL,
  ciphertext blob NOT NULL,
  updated_at datetime NOT NULL,
  UNIQUE (service_id, name)
);

-- heard_at is when a builder last posted to a building deployment, log or
-- heartbeat: a build not heard from for a while has lost its builder.
CREATE TABLE deployments (
  id integer PRIMARY KEY AUTOINCREMENT,
  service_id integer NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  actor_id integer REFERENCES users (id) ON DELETE SET NULL,
  kind text NOT NULL CHECK (kind IN ('push', 'manual', 'rollback', 'redeploy')),
  commit_sha text NOT NULL DEFAULT '',
  commit_message text NOT NULL DEFAULT '',
  image text NOT NULL DEFAULT '',
  settings json NOT NULL,
  variables_nonce blob,
  variables_ciphertext blob,
  status text NOT NULL DEFAULT 'queued'
    CHECK (status IN ('queued', 'building', 'deploying', 'active', 'failed', 'cancelled', 'removed')),
  error text,
  build_log text NOT NULL DEFAULT '',
  server_id integer,
  created_at datetime NOT NULL,
  started_at datetime,
  finished_at datetime,
  heard_at datetime
);
CREATE INDEX deployments_status_created_at ON deployments (status, created_at);
CREATE INDEX deployments_service_id ON deployments (service_id, id);

CREATE TABLE events (
  id integer PRIMARY KEY AUTOINCREMENT,
  actor_id integer REFERENCES users (id) ON DELETE SET NULL,
  action text NOT NULL,
  subject_type text,
  subject_id integer,
  details json NOT NULL DEFAULT '{}',
  created_at datetime NOT NULL
);
CREATE INDEX events_action ON events (action);
CREATE INDEX events_actor_id ON events (actor_id);
CREATE INDEX events_created_at ON events (created_at);
CREATE INDEX events_subject ON events (subject_type, subject_id);

-- What the agents see running. service_id is set when the container is one
-- of Meridian's services (Kaji app "svc-<id>").
CREATE TABLE placements (
  id integer PRIMARY KEY AUTOINCREMENT,
  server_id integer NOT NULL REFERENCES servers (id),
  service_id integer REFERENCES services (id) ON DELETE SET NULL,
  container_id text NOT NULL,
  name text NOT NULL,
  kind text NOT NULL DEFAULT 'app',
  service text,
  role text,
  destination text NOT NULL DEFAULT '',
  image text,
  version text,
  state text,
  health text,
  started_at datetime,
  UNIQUE (server_id, container_id)
);
CREATE INDEX placements_service_id ON placements (service_id);

-- What each node last said about each unit. deployment_id has no foreign
-- key: a removed service's reports outlive it, so removal can tell.
CREATE TABLE unit_reports (
  id integer PRIMARY KEY AUTOINCREMENT,
  server_id integer NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  unit_key text NOT NULL,
  deployment_id integer NOT NULL,
  fingerprint text NOT NULL,
  status text NOT NULL,
  error text,
  UNIQUE (server_id, unit_key)
);

-- Secrets of Meridian itself, such as the GitHub App's key, sealed with the
-- AAD "global/<name>".
CREATE TABLE global_secrets (
  name text PRIMARY KEY,
  nonce blob NOT NULL,
  ciphertext blob NOT NULL,
  updated_at datetime NOT NULL
);
