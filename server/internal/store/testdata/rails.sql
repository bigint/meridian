PRAGMA foreign_keys=OFF;
BEGIN TRANSACTION;
CREATE TABLE IF NOT EXISTS "accounts" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "location_name" varchar, "latitude" float, "longitude" float, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE TABLE IF NOT EXISTS "projects" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "name" varchar NOT NULL, "git_host" varchar DEFAULT 'github' NOT NULL, "repo_full_name" varchar NOT NULL, "default_branch" varchar DEFAULT 'main' NOT NULL, "installation_id" bigint, "config_globs" json DEFAULT '["config/deploy*.yml"]' NOT NULL, "direct_commits" boolean DEFAULT FALSE NOT NULL, "last_synced_sha" varchar, "synced_at" datetime(6), "config_errors" json DEFAULT '[]' NOT NULL, "parse_failed_sha" varchar, "parse_failures" integer DEFAULT 0 NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, "checked_at" datetime(6), "sync_error" varchar);
CREATE TABLE IF NOT EXISTS "servers" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "machine_id" varchar, "name" varchar NOT NULL, "hostname" varchar NOT NULL, "labels" json DEFAULT '{}' NOT NULL, "latitude" float, "longitude" float, "agent_version" varchar, "interval_seconds" integer, "last_seen_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE TABLE IF NOT EXISTS "users" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "name" varchar, "email_address" varchar NOT NULL, "password_digest" varchar NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
INSERT INTO users VALUES(1,'Ada','ada@example.com','$2a$04$FZyt1sJbLSgjFoUDn4tgaOCuKhBrBOlyf1n90CGUcaWdwsFjk5kbm','2026-12-01 08:37:33.624408','2026-12-01 08:37:33.624408');
CREATE TABLE IF NOT EXISTS "agent_tokens" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "server_id" integer, "label" varchar NOT NULL, "digest" varchar NOT NULL, "fleet" boolean DEFAULT FALSE NOT NULL, "last_used_at" datetime(6), "revoked_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_3d72e841eb"
FOREIGN KEY ("server_id")
  REFERENCES "servers" ("id")
);
CREATE TABLE IF NOT EXISTS "apps" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "project_id" integer NOT NULL, "service" varchar NOT NULL, "config_path" varchar NOT NULL, "destination" varchar DEFAULT '' NOT NULL, "kind" varchar DEFAULT 'other' NOT NULL, "image" varchar, "hostnames" json DEFAULT '[]' NOT NULL, "roles" json DEFAULT '[]' NOT NULL, "accessories" json DEFAULT '[]' NOT NULL, "secret_names" json DEFAULT '[]' NOT NULL, "version_path" varchar, "source_shas" json DEFAULT '{}' NOT NULL, "source_repo" varchar, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_d296c622dc"
FOREIGN KEY ("project_id")
  REFERENCES "projects" ("id")
);
CREATE TABLE IF NOT EXISTS "assignments" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "app_id" integer NOT NULL, "server_id" integer NOT NULL, "role" varchar NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_261fb21cca"
FOREIGN KEY ("app_id")
  REFERENCES "apps" ("id")
, CONSTRAINT "fk_rails_20e4fef60a"
FOREIGN KEY ("server_id")
  REFERENCES "servers" ("id")
);
CREATE TABLE IF NOT EXISTS "deploys" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "app_id" integer NOT NULL, "release_id" integer, "actor_id" integer, "kind" varchar DEFAULT 'deploy' NOT NULL, "version" varchar NOT NULL, "commit_sha" varchar NOT NULL, "status" varchar DEFAULT 'pending' NOT NULL, "conclusion" varchar, "ci_run_id" bigint, "ci_url" varchar, "ci_updated_at" datetime(6), "started_at" datetime(6), "finished_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_294c687f02"
FOREIGN KEY ("release_id")
  REFERENCES "releases" ("id")
, CONSTRAINT "fk_rails_7de17e618f"
FOREIGN KEY ("app_id")
  REFERENCES "apps" ("id")
, CONSTRAINT "fk_rails_49af3cc358"
FOREIGN KEY ("actor_id")
  REFERENCES "users" ("id")
);
CREATE TABLE IF NOT EXISTS "events" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "actor_id" integer, "action" varchar NOT NULL, "subject_type" varchar, "subject_id" integer, "details" json DEFAULT '{}' NOT NULL, "created_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_2c515e778f"
FOREIGN KEY ("actor_id")
  REFERENCES "users" ("id")
);
CREATE TABLE IF NOT EXISTS "placements" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "server_id" integer NOT NULL, "app_id" integer, "container_id" varchar NOT NULL, "name" varchar NOT NULL, "kind" varchar DEFAULT 'app' NOT NULL, "service" varchar, "role" varchar, "destination" varchar DEFAULT '' NOT NULL, "image" varchar, "version" varchar, "state" varchar, "health" varchar, "started_at" datetime(6), "observed_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_9ffd96f494"
FOREIGN KEY ("app_id")
  REFERENCES "apps" ("id")
, CONSTRAINT "fk_rails_4a7bb7e064"
FOREIGN KEY ("server_id")
  REFERENCES "servers" ("id")
);
CREATE TABLE IF NOT EXISTS "releases" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "app_id" integer NOT NULL, "version" varchar NOT NULL, "commit_sha" varchar NOT NULL, "author" varchar, "committed_at" datetime(6) NOT NULL, "message" varchar, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_01a5191e2d"
FOREIGN KEY ("app_id")
  REFERENCES "apps" ("id")
);
CREATE TABLE IF NOT EXISTS "secret_names" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "project_id" integer NOT NULL, "name" varchar NOT NULL, "apps" json DEFAULT '[]' NOT NULL, "last_set_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_eaa544aa4c"
FOREIGN KEY ("project_id")
  REFERENCES "projects" ("id")
);
CREATE TABLE IF NOT EXISTS "sessions" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "user_id" integer NOT NULL, "ip_address" varchar, "user_agent" varchar, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_758836b4f0"
FOREIGN KEY ("user_id")
  REFERENCES "users" ("id")
);
INSERT INTO sessions VALUES(1,1,'192.0.2.1','fixture','2026-12-01 08:37:33.632104','2026-12-01 08:37:33.632104');
CREATE TABLE IF NOT EXISTS "schema_migrations" ("version" varchar NOT NULL PRIMARY KEY);
INSERT INTO schema_migrations VALUES('20261130120000');
INSERT INTO schema_migrations VALUES('20261128120000');
INSERT INTO schema_migrations VALUES('20261125171433');
CREATE TABLE IF NOT EXISTS "ar_internal_metadata" ("key" varchar NOT NULL PRIMARY KEY, "value" varchar, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
INSERT INTO ar_internal_metadata VALUES('environment','test','2026-12-01 08:37:28.742065','2026-12-01 08:37:28.742066');
INSERT INTO ar_internal_metadata VALUES('schema_sha1','7c73ee122d1ebd8fc22fa0b78e20ca1f93405989','2026-12-01 08:37:28.742471','2026-12-01 08:37:28.742472');
PRAGMA writable_schema=ON;
CREATE TABLE IF NOT EXISTS sqlite_sequence(name,seq);
DELETE FROM sqlite_sequence;
INSERT INTO sqlite_sequence VALUES('agent_tokens',0);
INSERT INTO sqlite_sequence VALUES('apps',0);
INSERT INTO sqlite_sequence VALUES('assignments',0);
INSERT INTO sqlite_sequence VALUES('deploys',0);
INSERT INTO sqlite_sequence VALUES('events',0);
INSERT INTO sqlite_sequence VALUES('placements',0);
INSERT INTO sqlite_sequence VALUES('releases',0);
INSERT INTO sqlite_sequence VALUES('secret_names',0);
INSERT INTO sqlite_sequence VALUES('sessions',1);
INSERT INTO sqlite_sequence VALUES('users',1);
CREATE UNIQUE INDEX "index_projects_on_repo_full_name" ON "projects" ("repo_full_name");
CREATE INDEX "index_servers_on_hostname" ON "servers" ("hostname");
CREATE UNIQUE INDEX "index_servers_on_machine_id" ON "servers" ("machine_id");
CREATE INDEX "index_servers_on_name" ON "servers" ("name");
CREATE UNIQUE INDEX "index_users_on_email_address" ON "users" ("email_address");
CREATE UNIQUE INDEX "index_agent_tokens_on_digest" ON "agent_tokens" ("digest");
CREATE INDEX "index_agent_tokens_on_server_id" ON "agent_tokens" ("server_id");
CREATE UNIQUE INDEX "index_apps_on_project_id_and_config_path_and_destination" ON "apps" ("project_id", "config_path", "destination");
CREATE INDEX "index_apps_on_service" ON "apps" ("service");
CREATE UNIQUE INDEX "index_assignments_on_app_id_and_server_id_and_role" ON "assignments" ("app_id", "server_id", "role");
CREATE INDEX "index_assignments_on_server_id" ON "assignments" ("server_id");
CREATE INDEX "index_deploys_on_actor_id" ON "deploys" ("actor_id");
CREATE UNIQUE INDEX "index_deploys_on_app_id_and_commit_sha" ON "deploys" ("app_id", "commit_sha");
CREATE INDEX "index_deploys_on_commit_sha" ON "deploys" ("commit_sha");
CREATE INDEX "index_deploys_on_release_id" ON "deploys" ("release_id");
CREATE INDEX "index_events_on_action" ON "events" ("action");
CREATE INDEX "index_events_on_actor_id" ON "events" ("actor_id");
CREATE INDEX "index_events_on_created_at" ON "events" ("created_at");
CREATE INDEX "index_events_on_subject" ON "events" ("subject_type", "subject_id");
CREATE INDEX "index_placements_on_app_id" ON "placements" ("app_id");
CREATE UNIQUE INDEX "index_placements_on_server_id_and_container_id" ON "placements" ("server_id", "container_id");
CREATE UNIQUE INDEX "index_releases_on_app_id_and_commit_sha" ON "releases" ("app_id", "commit_sha");
CREATE INDEX "index_releases_on_app_id_and_committed_at" ON "releases" ("app_id", "committed_at");
CREATE UNIQUE INDEX "index_secret_names_on_project_id_and_name" ON "secret_names" ("project_id", "name");
CREATE INDEX "index_sessions_on_user_id" ON "sessions" ("user_id");
PRAGMA writable_schema=OFF;
COMMIT;
