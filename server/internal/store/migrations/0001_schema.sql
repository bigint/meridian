-- Meridian's schema: the database is the record. A project holds services; a
-- service's settings are one JSON document, with a staged draft beside it; a
-- deployment snapshots the image, the settings and the sealed variables.
CREATE TABLE "accounts" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "location_name" varchar, "latitude" float, "longitude" float, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);

CREATE TABLE "users" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "name" varchar, "email_address" varchar NOT NULL, "password_digest" varchar NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX "index_users_on_email_address" ON "users" ("email_address");

CREATE TABLE "sessions" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "user_id" integer NOT NULL REFERENCES "users" ("id") ON DELETE CASCADE, "ip_address" varchar, "user_agent" varchar, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE INDEX "index_sessions_on_user_id" ON "sessions" ("user_id");

-- An invite to join the team. Only the token's digest is kept.
CREATE TABLE "invites" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "digest" varchar NOT NULL, "email" varchar NOT NULL, "invited_by" integer REFERENCES "users" ("id") ON DELETE SET NULL, "expires_at" datetime(6) NOT NULL, "accepted_at" datetime(6), "created_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX "index_invites_on_digest" ON "invites" ("digest");

-- roles is a subset of ["control","builder","node"]. mesh_index numbers every
-- server on the mesh; node_index numbers nodes, for their container subnet.
-- memory_free is bytes of memory free at the last snapshot that said, for
-- placement.
CREATE TABLE "servers" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "machine_id" varchar, "name" varchar NOT NULL, "hostname" varchar NOT NULL, "labels" json DEFAULT '{}' NOT NULL, "latitude" float, "longitude" float, "agent_version" varchar, "interval_seconds" integer, "last_seen_at" datetime(6), "roles" json DEFAULT '[]' NOT NULL, "public_ip" varchar, "mesh_index" integer, "node_index" integer, "wg_public_key" varchar, "memory_free" integer, "deleted_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE INDEX "index_servers_on_hostname" ON "servers" ("hostname");
CREATE UNIQUE INDEX "index_servers_on_machine_id" ON "servers" ("machine_id");
CREATE INDEX "index_servers_on_name" ON "servers" ("name");
CREATE UNIQUE INDEX "index_servers_on_mesh_index" ON "servers" ("mesh_index");
CREATE UNIQUE INDEX "index_servers_on_node_index" ON "servers" ("node_index");

CREATE TABLE "agent_tokens" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "server_id" integer REFERENCES "servers" ("id"), "label" varchar NOT NULL, "digest" varchar NOT NULL, "fleet" boolean DEFAULT FALSE NOT NULL, "last_used_at" datetime(6), "revoked_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX "index_agent_tokens_on_digest" ON "agent_tokens" ("digest");
CREATE INDEX "index_agent_tokens_on_server_id" ON "agent_tokens" ("server_id");

-- A single-use token a new server joins with. Only the digest is kept.
CREATE TABLE "join_tokens" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "digest" varchar NOT NULL, "roles" json DEFAULT '[]' NOT NULL, "expires_at" datetime(6) NOT NULL, "used_at" datetime(6), "server_id" integer REFERENCES "servers" ("id") ON DELETE SET NULL, "created_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX "index_join_tokens_on_digest" ON "join_tokens" ("digest");

CREATE TABLE "projects" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "name" varchar NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX "index_projects_on_name" ON "projects" ("name");

-- settings is service.Settings as JSON; draft the staged one, NULL when none.
-- server_id is the node the service is placed on. last_head is the newest
-- commit of the branch Meridian has seen.
CREATE TABLE "services" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "project_id" integer NOT NULL REFERENCES "projects" ("id") ON DELETE CASCADE, "name" varchar NOT NULL, "settings" json NOT NULL, "draft" json, "server_id" integer REFERENCES "servers" ("id") ON DELETE SET NULL, "domain" varchar, "auto_deploy_paused_at" datetime(6), "variables_changed_at" datetime(6), "last_head" varchar, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX "index_services_on_project_id_and_name" ON "services" ("project_id", "name");

CREATE TABLE "variables" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "service_id" integer NOT NULL REFERENCES "services" ("id") ON DELETE CASCADE, "name" varchar NOT NULL, "nonce" blob NOT NULL, "ciphertext" blob NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX "index_variables_on_service_id_and_name" ON "variables" ("service_id", "name");

CREATE TABLE "deployments" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "service_id" integer NOT NULL REFERENCES "services" ("id") ON DELETE CASCADE, "actor_id" integer REFERENCES "users" ("id") ON DELETE SET NULL, "kind" varchar NOT NULL CHECK (kind IN ('push', 'manual', 'rollback', 'redeploy')), "commit_sha" varchar NOT NULL DEFAULT '', "commit_message" varchar NOT NULL DEFAULT '', "image" varchar NOT NULL DEFAULT '', "settings" json NOT NULL, "variables_nonce" blob, "variables_ciphertext" blob, "status" varchar NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'building', 'deploying', 'active', 'failed', 'cancelled', 'removed')), "error" varchar, "build_log" TEXT NOT NULL DEFAULT '', "server_id" integer, "created_at" datetime(6) NOT NULL, "started_at" datetime(6), "finished_at" datetime(6));
CREATE INDEX "index_deployments_on_status_and_created_at" ON "deployments" ("status", "created_at");
CREATE INDEX "index_deployments_on_service_id" ON "deployments" ("service_id", "id");

CREATE TABLE "events" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "actor_id" integer REFERENCES "users" ("id") ON DELETE SET NULL, "action" varchar NOT NULL, "subject_type" varchar, "subject_id" integer, "details" json DEFAULT '{}' NOT NULL, "created_at" datetime(6) NOT NULL);
CREATE INDEX "index_events_on_action" ON "events" ("action");
CREATE INDEX "index_events_on_actor_id" ON "events" ("actor_id");
CREATE INDEX "index_events_on_created_at" ON "events" ("created_at");
CREATE INDEX "index_events_on_subject" ON "events" ("subject_type", "subject_id");

-- What the agents see running. service_id is set when the container is one
-- of Meridian's services (Kaji app "svc-<id>").
CREATE TABLE "placements" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "server_id" integer NOT NULL REFERENCES "servers" ("id"), "service_id" integer REFERENCES "services" ("id") ON DELETE SET NULL, "container_id" varchar NOT NULL, "name" varchar NOT NULL, "kind" varchar DEFAULT 'app' NOT NULL, "service" varchar, "role" varchar, "destination" varchar DEFAULT '' NOT NULL, "image" varchar, "version" varchar, "state" varchar, "health" varchar, "started_at" datetime(6), "observed_at" datetime(6) NOT NULL);
CREATE INDEX "index_placements_on_service_id" ON "placements" ("service_id");
CREATE UNIQUE INDEX "index_placements_on_server_id_and_container_id" ON "placements" ("server_id", "container_id");

-- What each node last said about each unit. deployment_id has no foreign
-- key: a removed service's reports outlive it, so removal can tell.
CREATE TABLE "unit_reports" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "server_id" integer NOT NULL REFERENCES "servers" ("id") ON DELETE CASCADE, "unit_key" varchar NOT NULL, "deployment_id" integer NOT NULL, "fingerprint" varchar NOT NULL, "status" varchar NOT NULL, "error" varchar, "reported_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX "index_unit_reports_on_server_id_and_unit_key" ON "unit_reports" ("server_id", "unit_key");

-- Secrets of Meridian itself, such as the GitHub App's key, sealed with the
-- AAD "global/<name>".
CREATE TABLE "global_secrets" ("name" TEXT PRIMARY KEY NOT NULL, "nonce" blob NOT NULL, "ciphertext" blob NOT NULL, "updated_at" datetime(6) NOT NULL);
