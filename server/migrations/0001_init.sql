-- Meridian's database: everything the control plane knows, in Postgres.
-- Analytics (metrics, logs, requests) live in ClickHouse, not here.
--
-- Conventions, which every table follows and every query may rely on:
--
-- * Ids are UUIDv7s Postgres makes (uuidv7()), read as `uuid.UUID`. Their
--   first bits are the time they were made, so ordering by id is ordering by
--   creation, and no id is ever reused for another row a client might still
--   name.
-- * Times are TIMESTAMPTZ, read and bound as `time.Time`, in UTC and whole
--   seconds (`store.Now`).
-- * JSON is JSONB of a stated shape (object or array), checked with
--   jsonb_typeof.
-- * Integers are BIGINT, read as `int64`; booleans are BOOLEAN.
-- * Secrets are BYTEA sealed by the vault: a 12-byte nonce, then AES-256-GCM
--   ciphertext with its 16-byte tag, so at least 28 bytes.
-- * Digests of bearer tokens are 32-byte SHA-256 BYTEA; tokens are never
--   stored.
-- * Every foreign key is indexed and says what a delete does: CASCADE where
--   the row means nothing without its parent, SET NULL where it outlives it.
-- * Tables holding one row (the account, the GitHub App, Cloudflare,
--   retention) have `id = 1`; cloudflare_status and tunnel have `id = true`.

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

-- A user. role is their one install-wide role. last_seen_at is when they last
-- signed in or used a session (at most an hour late), kept here, not read
-- from sessions, because sign-out and expiry delete those rows.
CREATE TABLE users (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  name TEXT CHECK (name <> ''),
  email_address TEXT NOT NULL UNIQUE CHECK (email_address = lower(btrim(email_address)) AND email_address <> ''),
  password_hash TEXT NOT NULL CHECK (password_hash LIKE '$argon2id$%'),
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
  last_seen_at TIMESTAMPTZ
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

-- A link an Owner or Admin makes: an invite (a new user with this role) or a
-- password reset (for user_id). Only the token's digest is kept. A link lasts
-- until expires_at and works once: using it deletes it.
CREATE TABLE user_links (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  kind TEXT NOT NULL CHECK (kind IN ('invite', 'reset')),
  token_digest BYTEA NOT NULL UNIQUE CHECK (octet_length(token_digest) = 32),
  email_address TEXT NOT NULL CHECK (email_address = lower(btrim(email_address)) AND email_address <> ''),
  role TEXT CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
  user_id UUID REFERENCES users (id) ON DELETE CASCADE,
  created_by UUID REFERENCES users (id) ON DELETE SET NULL,
  created_at TIMESTAMPTZ NOT NULL,
  expires_at TIMESTAMPTZ NOT NULL,
  CHECK ((kind = 'invite') = (role IS NOT NULL)),
  CHECK ((kind = 'reset') = (user_id IS NOT NULL))
);

CREATE INDEX user_links_user_id ON user_links (user_id);
CREATE INDEX user_links_created_by ON user_links (created_by);
CREATE INDEX user_links_expires_at ON user_links (expires_at);
CREATE UNIQUE INDEX user_links_invite_email ON user_links (email_address) WHERE kind = 'invite';

-- Who did what. actor is the display name as it was then, or GitHub; the row
-- outlives the user, and project_id has no foreign key so it outlives the
-- project too. Newest first is ORDER BY id DESC. details names things and
-- never holds a secret value.
CREATE TABLE audit_log (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  at TIMESTAMPTZ NOT NULL,
  user_id UUID REFERENCES users (id) ON DELETE SET NULL,
  actor TEXT NOT NULL CHECK (actor <> ''),
  action TEXT NOT NULL,
  target_kind TEXT,
  target_id UUID,
  project_id UUID,
  details JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(details) = 'object')
);

CREATE INDEX audit_log_user_id ON audit_log (user_id);
CREATE INDEX audit_log_project_id ON audit_log (project_id);

-- A server is a machine an agent reports from. A deleted server keeps its
-- row for history but gives up its node index, so a new server can take it.
--
-- * node_index: which container subnet the server's units run on.
--   former_node_index is the one a deleted server gave up: its machine,
--   joining again, gets it back while no other node holds it, so the units'
--   network on the machine stays on its subnet.
-- * private_address: where the others reach it on the operator's own
--   private network, Tailscale or NetBird, which routes each node's
--   container subnet through that node.
-- * server_key: a key the server made itself, which proves a rejoining
--   server is the same machine.
-- * node_seen_at: when the server's meridian-node last fetched its desired
--   state, kept at most every 15 seconds: a deployment waits only for the
--   nodes whose meridian-node is fetching, whatever their snapshots say. NULL
--   until it first does.
-- * collect_health: the agent's last collect report.
-- * edge: takes public traffic, running the tunnel's connector and getting
--   the public routes. Every node is one until it's turned off.
-- * build_concurrency: how many builds a builder runs at once.
-- * region: one of the built-in regions (server/regions), for routing to the
--   nearest server; NULL until known.
-- * private_name: the name the installer looked private_address up by, such
--   as a Tailscale MagicDNS name; NULL when it was given the address.
-- * disk_used, disk_free: the root filesystem, as the agent last said: used
--   bytes and bytes free to use.
CREATE TABLE servers (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  machine_id TEXT UNIQUE,
  name TEXT NOT NULL,
  hostname TEXT NOT NULL,
  labels JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(labels) = 'object'),
  latitude DOUBLE PRECISION CHECK (latitude BETWEEN -90 AND 90),
  longitude DOUBLE PRECISION CHECK (longitude BETWEEN -180 AND 180),
  agent_version TEXT,
  last_seen_at TIMESTAMPTZ,
  roles JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(roles) = 'array'),
  node_index BIGINT UNIQUE CHECK (node_index BETWEEN 1 AND 16383),
  former_node_index BIGINT CHECK (former_node_index BETWEEN 1 AND 16383),
  proxy_address TEXT,
  memory_free BIGINT CHECK (memory_free >= 0),
  collect_health JSONB CHECK (collect_health IS NULL OR jsonb_typeof(collect_health) = 'object'),
  node_seen_at TIMESTAMPTZ,
  deleted_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  server_key TEXT NOT NULL,
  edge BOOLEAN NOT NULL DEFAULT TRUE,
  private_address TEXT,
  build_concurrency INTEGER NOT NULL DEFAULT 1 CHECK (build_concurrency >= 1),
  region TEXT,
  private_name TEXT,
  disk_used BIGINT CHECK (disk_used >= 0),
  disk_free BIGINT CHECK (disk_free >= 0),
  CHECK (deleted_at IS NULL OR node_index IS NULL),
  CHECK (deleted_at IS NOT NULL OR former_node_index IS NULL)
);

CREATE INDEX servers_name ON servers (name, id);
CREATE INDEX servers_hostname ON servers (hostname);
CREATE UNIQUE INDEX servers_live_server_key ON servers (server_key)
  WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX servers_live_private_address ON servers (private_address)
  WHERE deleted_at IS NULL AND private_address IS NOT NULL;

-- The bearer token each server reports with, which names it. A server joins
-- with a join token and gets its own.
CREATE TABLE agent_tokens (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  server_id UUID REFERENCES servers (id) ON DELETE SET NULL,
  digest BYTEA NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
  revoked_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX agent_tokens_server_id ON agent_tokens (server_id);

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
-- starting with a letter, 1 to 31 long (service.ValidName).
CREATE TABLE projects (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  name TEXT NOT NULL UNIQUE CHECK (name ~ '^[a-z][a-z0-9-]{0,30}$'),
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

-- A service's settings are what runs; its draft is what the UI has changed
-- and not applied yet. Both are service.Settings as JSON. draft_nodes are
-- the nodes it is set to run on, staged with its other changes: the
-- deployment that applies them runs there, and they become its
-- service_nodes once it goes live. NULL is no change.
CREATE TABLE services (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  project_id UUID NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (name ~ '^[a-z][a-z0-9-]{0,30}$'),
  settings JSONB NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
  draft JSONB CHECK (draft IS NULL OR jsonb_typeof(draft) = 'object'),
  last_head TEXT,
  auto_deploy_paused_at TIMESTAMPTZ,
  variables_changed_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  draft_nodes UUID[] CHECK (draft_nodes IS NULL OR cardinality(draft_nodes) > 0),
  UNIQUE (project_id, name)
);

-- The nodes each service runs on: one by default, which Meridian picks on
-- its first deploy, or more to run it in several places. A service that
-- never deployed has none.
CREATE TABLE service_nodes (
  service_id UUID NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  server_id UUID NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  PRIMARY KEY (service_id, server_id)
);

CREATE INDEX service_nodes_server_id ON service_nodes (server_id);

-- Where a service's card sits on its project's canvas, in the canvas's
-- pixels. A service with none is laid out by the page. Nothing that runs
-- reads it, so the change feed doesn't hear it.
CREATE TABLE service_positions (
  service_id UUID PRIMARY KEY REFERENCES services (id) ON DELETE CASCADE,
  x INTEGER NOT NULL,
  y INTEGER NOT NULL
);

-- Volumes removed, or whose service was deleted: every node deletes them,
-- data and all, once nothing mounts them. Kept for 30 days, so a node that
-- was down at the time still hears of it.
CREATE TABLE dropped_volumes (
  volume_id UUID PRIMARY KEY,
  service_id UUID NOT NULL,
  dropped_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX dropped_volumes_service_id ON dropped_volumes (service_id);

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
-- nodes: the nodes it runs on: the staged ones for the deployment that
-- applies them, else its service's service_nodes as they were when it
-- started deploying, so an earlier deployment keeps its own nodes while a
-- later one moves. NULL, or none of them live, is the service's
-- service_nodes.
-- build_log_bytes: the total of its build_log_chunks; past
-- proto.MaxBuildLogBytes the oldest go, and build_log_cut is set.
-- notified_at: when the leader told users it went live or failed.
CREATE TABLE deployments (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  service_id UUID NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  actor_id UUID REFERENCES users (id) ON DELETE SET NULL,
  kind TEXT NOT NULL CHECK (kind IN ('push', 'manual', 'rollback', 'redeploy')),
  commit_sha TEXT CHECK (commit_sha <> ''),
  commit_message TEXT CHECK (commit_message <> ''),
  image TEXT CHECK (image <> ''),
  settings JSONB NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
  variables BYTEA NOT NULL CHECK (octet_length(variables) >= 28),
  status TEXT NOT NULL DEFAULT 'queued' CHECK (
    status IN ('queued', 'building', 'deploying', 'active', 'failed', 'cancelled', 'removed')
  ),
  error TEXT,
  build_log_cut BOOLEAN NOT NULL DEFAULT false,
  builder_id UUID REFERENCES servers (id) ON DELETE SET NULL,
  image_removed_at TIMESTAMPTZ,
  image_pruned_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  started_at TIMESTAMPTZ,
  finished_at TIMESTAMPTZ,
  heard_at TIMESTAMPTZ,
  nodes UUID[],
  build_log_bytes BIGINT NOT NULL DEFAULT 0 CHECK (build_log_bytes >= 0),
  notified_at TIMESTAMPTZ
);

CREATE INDEX deployments_service_id ON deployments (service_id, id);
CREATE INDEX deployments_service_status ON deployments (service_id, status, id);
CREATE INDEX deployments_status_created_at ON deployments (status, created_at, id);
CREATE INDEX deployments_actor_id ON deployments (actor_id);
CREATE INDEX deployments_builder_id ON deployments (builder_id);
CREATE INDEX deployments_to_notify ON deployments (id)
  WHERE notified_at IS NULL AND status IN ('active', 'failed', 'removed');

-- A deployment's status moves only forward, so a bug can't bring a finished
-- deployment back or skip a step:
--
--   queued     → building, failed, cancelled
--   building   → queued (its builder went away), deploying, failed, cancelled
--   deploying  → active, failed, cancelled
--   active     → removed
--
-- failed, cancelled and removed are final. Any other move fails the
-- statement with check_violation, and its transaction rolls back.
CREATE FUNCTION deployment_status_moves() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status = OLD.status OR (OLD.status, NEW.status) IN (
    ('queued', 'building'), ('queued', 'failed'), ('queued', 'cancelled'),
    ('building', 'queued'), ('building', 'deploying'), ('building', 'failed'), ('building', 'cancelled'),
    ('deploying', 'active'), ('deploying', 'failed'), ('deploying', 'cancelled'),
    ('active', 'removed')
  ) THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'deployment % can''t go from % to %', OLD.id, OLD.status, NEW.status
    USING ERRCODE = 'check_violation';
END;
$$;

CREATE TRIGGER deployment_status_moves
  BEFORE UPDATE OF status ON deployments
  FOR EACH ROW EXECUTE FUNCTION deployment_status_moves();

-- A build's log is kept as the builder posted it, one row a post, so a post
-- adds a row instead of rewriting the whole log.
CREATE TABLE build_log_chunks (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  deployment_id UUID NOT NULL REFERENCES deployments (id) ON DELETE CASCADE,
  text TEXT NOT NULL
);

CREATE INDEX build_log_chunks_deployment_id ON build_log_chunks (deployment_id, id);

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
  service TEXT CHECK (service <> ''),
  image TEXT CHECK (image <> ''),
  version TEXT CHECK (version <> ''),
  state TEXT CHECK (state <> ''),
  health TEXT CHECK (health <> ''),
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
-- unit's apply takes at most proto.UnitTimeout, so a unit still applying long
-- after it was reported was cut short: the node no longer counts as busy on
-- it.
-- volume_bytes: what the unit's volume holds, as its node last measured it.
CREATE TABLE unit_reports (
  server_id UUID NOT NULL REFERENCES servers (id) ON DELETE CASCADE,
  unit_key TEXT NOT NULL,
  deployment_id UUID NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('applying', 'succeeded', 'failed', 'removed')),
  error TEXT,
  address TEXT,
  reported_at TIMESTAMPTZ NOT NULL,
  volume_bytes BIGINT,
  volume_measured_at TIMESTAMPTZ,
  PRIMARY KEY (server_id, unit_key)
);

CREATE INDEX unit_reports_status ON unit_reports (status, server_id);
CREATE INDEX unit_reports_deployment_id ON unit_reports (deployment_id);
CREATE INDEX unit_reports_volume ON unit_reports (unit_key) WHERE volume_bytes IS NOT NULL;

-- Meridian's own secrets, each sealed for its name: the Cloudflare API
-- token, and the GitHub App's private key and webhook secret.
CREATE TABLE global_secrets (
  name TEXT PRIMARY KEY CHECK (name IN ('cloudflare_api_token', 'github_app_key', 'github_webhook_secret')),
  value BYTEA NOT NULL CHECK (octet_length(value) >= 28),
  updated_at TIMESTAMPTZ NOT NULL
);

-- The Cloudflare account the API token works in.
CREATE TABLE cloudflare (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  account_id TEXT NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

-- The one GitHub App, made by hand on GitHub and its keys pasted into
-- Settings: GitHub's id and slug for it, its name and page, and the account
-- that owns it. Its webhook always sends to MERIDIAN_URL's /hooks/github.
CREATE TABLE github_app (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  app_id BIGINT NOT NULL,
  slug TEXT NOT NULL CHECK (slug <> ''),
  name TEXT NOT NULL CHECK (name <> ''),
  html_url TEXT NOT NULL CHECK (html_url <> ''),
  owner TEXT NOT NULL CHECK (owner <> ''),
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

-- The fleet's one Cloudflare Tunnel. Every edge runs a connector of it. Its
-- status is Cloudflare's word, kept as given.
CREATE TABLE tunnel (
  id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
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
-- SHA-256 of the token it runs. The reconciler tells whose each of a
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
  UNIQUE (zone_id, name)
);

CREATE INDEX dns_records_service_id ON dns_records (service_id);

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

-- Every change desired state reads leaves a row here, in its own transaction,
-- and wakes the control planes listening on "changes". A reader takes only
-- rows whose transaction (xid) is below every running one, so a transaction
-- that commits late can't leave a row behind one already taken.
CREATE TABLE changes (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  xid XID8 NOT NULL DEFAULT pg_current_xact_id(),
  topic TEXT NOT NULL,
  key UUID,
  at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX changes_xid ON changes (xid, id);
CREATE INDEX changes_at ON changes (at);

-- Arguments: the topic, then the column holding the key ('' for none).
CREATE FUNCTION note_change() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  key_column TEXT := NULLIF(TG_ARGV[1], '');
  old_key UUID;
  new_key UUID;
BEGIN
  IF TG_OP <> 'INSERT' THEN
    old_key := (to_jsonb(OLD) ->> key_column)::uuid;
    INSERT INTO changes (topic, key) VALUES (TG_ARGV[0], old_key);
  END IF;
  IF TG_OP <> 'DELETE' THEN
    new_key := (to_jsonb(NEW) ->> key_column)::uuid;
    IF TG_OP = 'INSERT' OR new_key IS DISTINCT FROM old_key THEN
      INSERT INTO changes (topic, key) VALUES (TG_ARGV[0], new_key);
    END IF;
  END IF;
  PERFORM pg_notify('changes', '');
  RETURN NULL;
END
$$;

-- Updates count only when a column other than the ignored ones moved, so
-- liveness checkpoints, build log posts, report heartbeats and free memory
-- and disk write none.
CREATE TRIGGER servers_added_or_removed AFTER INSERT OR DELETE ON servers
  FOR EACH ROW EXECUTE FUNCTION note_change('server', 'id');
CREATE TRIGGER servers_changed AFTER UPDATE ON servers
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{last_seen_at,node_seen_at,memory_free,disk_used,disk_free,collect_health,updated_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{last_seen_at,node_seen_at,memory_free,disk_used,disk_free,collect_health,updated_at}'::text[])
  ) EXECUTE FUNCTION note_change('server', 'id');

CREATE TRIGGER services_added_or_removed AFTER INSERT OR DELETE ON services
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'id');
CREATE TRIGGER services_changed AFTER UPDATE ON services
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{draft,draft_nodes,updated_at,last_head,variables_changed_at,auto_deploy_paused_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{draft,draft_nodes,updated_at,last_head,variables_changed_at,auto_deploy_paused_at}'::text[])
  ) EXECUTE FUNCTION note_change('service', 'id');

CREATE TRIGGER deployments_added_or_removed AFTER INSERT OR DELETE ON deployments
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER deployments_changed AFTER UPDATE ON deployments
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{heard_at,build_log_bytes,build_log_cut,image_pruned_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{heard_at,build_log_bytes,build_log_cut,image_pruned_at}'::text[])
  ) EXECUTE FUNCTION note_change('service', 'service_id');

CREATE TRIGGER service_nodes_added_or_removed AFTER INSERT OR DELETE ON service_nodes
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER service_nodes_changed AFTER UPDATE ON service_nodes
  FOR EACH ROW WHEN (OLD IS DISTINCT FROM NEW) EXECUTE FUNCTION note_change('service', 'service_id');

CREATE TRIGGER service_domains_added_or_removed AFTER INSERT OR DELETE ON service_domains
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER service_domains_changed AFTER UPDATE ON service_domains
  FOR EACH ROW WHEN (OLD IS DISTINCT FROM NEW) EXECUTE FUNCTION note_change('service', 'service_id');

CREATE TRIGGER registry_credentials_added_or_removed AFTER INSERT OR DELETE ON registry_credentials
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER registry_credentials_changed AFTER UPDATE ON registry_credentials
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - 'updated_at') IS DISTINCT FROM (to_jsonb(NEW) - 'updated_at')
  ) EXECUTE FUNCTION note_change('service', 'service_id');

CREATE TRIGGER dropped_volumes_added_or_removed AFTER INSERT OR DELETE ON dropped_volumes
  FOR EACH ROW EXECUTE FUNCTION note_change('service', 'service_id');
CREATE TRIGGER dropped_volumes_changed AFTER UPDATE ON dropped_volumes
  FOR EACH ROW WHEN (OLD IS DISTINCT FROM NEW) EXECUTE FUNCTION note_change('service', 'service_id');

CREATE TRIGGER unit_reports_added_or_removed AFTER INSERT OR DELETE ON unit_reports
  FOR EACH ROW EXECUTE FUNCTION note_change('unit', 'server_id');
CREATE TRIGGER unit_reports_changed AFTER UPDATE ON unit_reports
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{reported_at,volume_bytes,volume_measured_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{reported_at,volume_bytes,volume_measured_at}'::text[])
  ) EXECUTE FUNCTION note_change('unit', 'server_id');

CREATE TRIGGER tunnel_added_or_removed AFTER INSERT OR DELETE ON tunnel
  FOR EACH ROW EXECUTE FUNCTION note_change('tunnel', '');
CREATE TRIGGER tunnel_changed AFTER UPDATE ON tunnel
  FOR EACH ROW WHEN (
    (to_jsonb(OLD) - '{status,connections,error,checked_at,updated_at}'::text[])
      IS DISTINCT FROM
    (to_jsonb(NEW) - '{status,connections,error,checked_at,updated_at}'::text[])
  ) EXECUTE FUNCTION note_change('tunnel', '');

-- More than one Meridian may serve the same records. Each says where its
-- peers reach it, and which agents' live lines it holds, so a replica whose
-- browser wants an agent's live data asks the replica that has its line.
CREATE TABLE replicas (
  id UUID PRIMARY KEY,
  url TEXT NOT NULL,
  seen_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE agent_lines (
  server_id UUID PRIMARY KEY REFERENCES servers (id) ON DELETE CASCADE,
  replica_id UUID NOT NULL
);

-- What the last Cloudflare pass found, for every replica's settings page:
-- only the leader runs the pass.
CREATE TABLE cloudflare_status (
  id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
  status JSONB NOT NULL
);

-- A volume on its way to a new node waits on the disk of the replica the old
-- node sent it to. Every replica reads here whether it has arrived, and which
-- replica to fetch it from.
CREATE TABLE volume_archives (
  deployment_id UUID PRIMARY KEY REFERENCES deployments (id) ON DELETE CASCADE,
  replica_id UUID NOT NULL
);

-- Where Meridian sends notifications: one row for each kind of channel that is
-- set. settings holds the kind's plain settings (for email: the SMTP server,
-- username and from address); secret its one secret (the SMTP password),
-- sealed for the kind. A new kind adds its name to the CHECK.
CREATE TABLE notification_channels (
  kind TEXT PRIMARY KEY CHECK (kind IN ('email')),
  settings JSONB NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
  secret BYTEA CHECK (octet_length(secret) >= 28),
  updated_at TIMESTAMPTZ NOT NULL
);

-- Each user's own switches for one project: no row means off.
CREATE TABLE project_notifications (
  project_id UUID NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  enabled BOOLEAN NOT NULL,
  deploy_succeeded BOOLEAN NOT NULL,
  deploy_failed BOOLEAN NOT NULL,
  domain_problem BOOLEAN NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (project_id, user_id)
);

CREATE INDEX project_notifications_user_id ON project_notifications (user_id);

-- A problem Owners were told of, open until it clears: told once when it opens.
CREATE TABLE alerts (
  key TEXT PRIMARY KEY CHECK (key <> ''),
  message TEXT NOT NULL,
  opened_at TIMESTAMPTZ NOT NULL
);
