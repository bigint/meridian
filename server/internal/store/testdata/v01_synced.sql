-- Written by v0.1, except that the apps rows' source_shas and the secret names
-- are regenerated for the Kaji fixture in server/testdata/infra. The JSON
-- column shapes and the other tables are what v0.1 wrote.
PRAGMA foreign_keys=OFF;
BEGIN TRANSACTION;
CREATE TABLE IF NOT EXISTS "accounts" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "location_name" varchar, "latitude" float, "longitude" float, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
INSERT INTO accounts VALUES(1,'Singapore',1.35,103.82,'2026-12-01 14:23:11.086312','2026-12-01 14:23:11.086882');
CREATE TABLE IF NOT EXISTS "projects" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "name" varchar NOT NULL, "git_host" varchar DEFAULT 'github' NOT NULL, "repo_full_name" varchar NOT NULL, "default_branch" varchar DEFAULT 'main' NOT NULL, "installation_id" bigint, "config_globs" json DEFAULT '["config/deploy*.yml"]' NOT NULL, "direct_commits" boolean DEFAULT FALSE NOT NULL, "last_synced_sha" varchar, "synced_at" datetime(6), "config_errors" json DEFAULT '[]' NOT NULL, "parse_failed_sha" varchar, "parse_failures" integer DEFAULT 0 NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, "checked_at" datetime(6), "sync_error" varchar);
INSERT INTO projects VALUES(1,'Infra','github','example/infra','main',1,'["deploy/*.yml"]',0,'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-12-01 14:23:11.610275','[{"class":"Kamal::ConfigurationError","message":"servers/web/hosts: should be an array","file":"deploy/broken.yml","line":6}]',NULL,0,'2026-12-01 14:23:11.092297','2026-12-01 14:23:11.610683','2026-12-01 14:23:11.626568',NULL);
CREATE TABLE IF NOT EXISTS "servers" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "machine_id" varchar, "name" varchar NOT NULL, "hostname" varchar NOT NULL, "labels" json DEFAULT '{}' NOT NULL, "latitude" float, "longitude" float, "agent_version" varchar, "interval_seconds" integer, "last_seen_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
INSERT INTO servers VALUES(1,NULL,'web-2.example.com','web-2.example.com','{}',NULL,NULL,NULL,NULL,NULL,'2026-12-01 14:23:11.588624','2026-12-01 14:23:11.588624');
INSERT INTO servers VALUES(2,NULL,'api-1.example.com','api-1.example.com','{}',NULL,NULL,NULL,NULL,NULL,'2026-12-01 14:23:11.589350','2026-12-01 14:23:11.589350');
INSERT INTO servers VALUES(3,NULL,'web-1.example.com','web-1.example.com','{}',NULL,NULL,NULL,NULL,NULL,'2026-12-01 14:23:11.595659','2026-12-01 14:23:11.595659');
INSERT INTO servers VALUES(4,NULL,'jobs-1.example.com','jobs-1.example.com','{}',NULL,NULL,NULL,NULL,NULL,'2026-12-01 14:23:11.597988','2026-12-01 14:23:11.597988');
INSERT INTO servers VALUES(5,NULL,'staging-1.example.com','staging-1.example.com','{}',NULL,NULL,NULL,NULL,NULL,'2026-12-01 14:23:11.602749','2026-12-01 14:23:11.602749');
CREATE TABLE IF NOT EXISTS "users" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "name" varchar, "email_address" varchar NOT NULL, "password_digest" varchar NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
INSERT INTO users VALUES(1,'Ada','ada@example.com','$2a$04$Ab3tFzae/O.69hWXYNC90uLlNffJnrrwJo58eK2nghoGHhqtvxHum','2026-12-01 14:23:11.083051','2026-12-01 14:23:11.083051');
CREATE TABLE IF NOT EXISTS "agent_tokens" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "server_id" integer, "label" varchar NOT NULL, "digest" varchar NOT NULL, "fleet" boolean DEFAULT FALSE NOT NULL, "last_used_at" datetime(6), "revoked_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_3d72e841eb"
FOREIGN KEY ("server_id")
  REFERENCES "servers" ("id")
);
CREATE TABLE IF NOT EXISTS "apps" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "project_id" integer NOT NULL, "service" varchar NOT NULL, "config_path" varchar NOT NULL, "destination" varchar DEFAULT '' NOT NULL, "kind" varchar DEFAULT 'other' NOT NULL, "image" varchar, "hostnames" json DEFAULT '[]' NOT NULL, "roles" json DEFAULT '[]' NOT NULL, "accessories" json DEFAULT '[]' NOT NULL, "secret_names" json DEFAULT '[]' NOT NULL, "version_path" varchar, "source_shas" json DEFAULT '{}' NOT NULL, "source_repo" varchar, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_d296c622dc"
FOREIGN KEY ("project_id")
  REFERENCES "projects" ("id")
);
INSERT INTO apps VALUES(1,1,'api','deploy/api.yml','','other','example/api','["api.example.com"]','[{"name":"web","hosts":["web-2.example.com","api-1.example.com"],"proxy":true}]','[{"name":"db","service":"api-db","image":"postgres:17","hosts":["db-1.example.com"],"secrets":[]}]','["API_TOKEN_PRODUCTION","DATABASE_URL","REGISTRY_PASSWORD"]',NULL,'{"deploy/api.yml":"da530975190ac873bcf1ba0c1d2e9717f0bf82d4"}',NULL,'2026-12-01 14:23:11.581642','2026-12-01 14:23:11.581642');
INSERT INTO apps VALUES(2,1,'blog','deploy/blog.yml','','other','example/blog','["blog.example.com"]','[{"name":"web","hosts":["web-1.example.com"],"proxy":true}]','[]','["REGISTRY_PASSWORD"]',NULL,'{"deploy/blog.yml":"75cbab162fbf43b07d35e9f01e5acdb1f19fabdc"}',NULL,'2026-12-01 14:23:11.594961','2026-12-01 14:23:11.594961');
INSERT INTO apps VALUES(3,1,'web','deploy/web.yml','production','other','example/web','["shop.example.com"]','[{"name":"job","hosts":["jobs-1.example.com"],"proxy":false},{"name":"web","hosts":["web-1.example.com","web-2.example.com"],"proxy":true}]','[]','["RAILS_MASTER_KEY","REGISTRY_PASSWORD"]','deploy/web.production.version','{"deploy/web.yml":"d4962772f7a7491240cbb1bf99542c6944288bd1","deploy/web.production.yml":"16ac175a96f91f8ee4676fa95e8b48eeb232469b","deploy/web.production.version":"279acb7cfbfca7e0045f0a8669e7d7e7b6ebbccd"}',NULL,'2026-12-01 14:23:11.597320','2026-12-01 14:23:11.597320');
INSERT INTO apps VALUES(4,1,'web','deploy/web.yml','staging','other','example/web','["staging.shop.example.com"]','[{"name":"web","hosts":["staging-1.example.com"],"proxy":true}]','[]','["RAILS_MASTER_KEY","REGISTRY_PASSWORD"]',NULL,'{"deploy/web.yml":"d4962772f7a7491240cbb1bf99542c6944288bd1","deploy/web.staging.yml":"c966fe1a2fb677037876d8c741acf828508f7520"}',NULL,'2026-12-01 14:23:11.602025','2026-12-01 14:23:11.602025');
CREATE TABLE IF NOT EXISTS "assignments" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "app_id" integer NOT NULL, "server_id" integer NOT NULL, "role" varchar NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_261fb21cca"
FOREIGN KEY ("app_id")
  REFERENCES "apps" ("id")
, CONSTRAINT "fk_rails_20e4fef60a"
FOREIGN KEY ("server_id")
  REFERENCES "servers" ("id")
);
INSERT INTO assignments VALUES(1,1,1,'web','2026-12-01 14:23:11.591593','2026-12-01 14:23:11.591593');
INSERT INTO assignments VALUES(2,1,2,'web','2026-12-01 14:23:11.592368','2026-12-01 14:23:11.592368');
INSERT INTO assignments VALUES(3,2,3,'web','2026-12-01 14:23:11.596454','2026-12-01 14:23:11.596454');
INSERT INTO assignments VALUES(4,3,4,'job','2026-12-01 14:23:11.598945','2026-12-01 14:23:11.598945');
INSERT INTO assignments VALUES(5,3,3,'web','2026-12-01 14:23:11.599811','2026-12-01 14:23:11.599811');
INSERT INTO assignments VALUES(6,3,1,'web','2026-12-01 14:23:11.600652','2026-12-01 14:23:11.600652');
INSERT INTO assignments VALUES(7,4,5,'web','2026-12-01 14:23:11.603572','2026-12-01 14:23:11.603572');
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
INSERT INTO deploys VALUES(1,3,4,NULL,'deploy','v42','cccccccccccccccccccccccccccccccccccccccc','completed','success',77,'https://github.com/example/infra/actions/runs/77','2026-12-01 08:05:00','2026-12-01 08:00:00','2026-12-01 08:05:00','2026-12-01 14:23:11.619406','2026-12-01 14:23:11.619406');
CREATE TABLE IF NOT EXISTS "events" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "actor_id" integer, "action" varchar NOT NULL, "subject_type" varchar, "subject_id" integer, "details" json DEFAULT '{}' NOT NULL, "created_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_2c515e778f"
FOREIGN KEY ("actor_id")
  REFERENCES "users" ("id")
);
INSERT INTO events VALUES(1,NULL,'app.deploy.success','App',3,'{"summary":"Deploy of web · production at v42 succeeded","by":"Git","version":"v42","commit":"cccccccccccccccccccccccccccccccccccccccc","ci_url":"https://github.com/example/infra/actions/runs/77"}','2026-12-01 14:23:11.623272');
INSERT INTO events VALUES(2,1,'project.created','Project',1,'{"summary":"Added example/infra"}','2026-12-01 14:23:11.627142');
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
INSERT INTO releases VALUES(1,1,'85c4d1f','85c4d1f7faee4102377baeaae41e5d59e580484f','Ada Example','2026-12-01 13:23:11','Change deploy/api.yml','2026-12-01 14:23:11.594645','2026-12-01 14:23:11.594645');
INSERT INTO releases VALUES(2,2,'e8cda61','e8cda61540934e056d52af6999c255d491e04faa','Ada Example','2026-12-01 13:23:11','Change deploy/blog.yml','2026-12-01 14:23:11.597049','2026-12-01 14:23:11.597049');
INSERT INTO releases VALUES(3,3,'v41','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','Ada Example','2026-12-01 12:23:11','Change deploy/web.production.version','2026-12-01 14:23:11.601381','2026-12-01 14:23:11.601381');
INSERT INTO releases VALUES(4,3,'v42','cccccccccccccccccccccccccccccccccccccccc','Ada Example','2026-12-01 13:23:11','Change deploy/web.production.version','2026-12-01 14:23:11.601749','2026-12-01 14:23:11.601749');
INSERT INTO releases VALUES(5,4,'cac050e','cac050e5cdb9599e3c49408135d49941ac083696','Ada Example','2026-12-01 13:23:11','Change deploy/web.staging.yml','2026-12-01 14:23:11.604208','2026-12-01 14:23:11.604208');
CREATE TABLE IF NOT EXISTS "secret_names" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "project_id" integer NOT NULL, "name" varchar NOT NULL, "apps" json DEFAULT '[]' NOT NULL, "last_set_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_eaa544aa4c"
FOREIGN KEY ("project_id")
  REFERENCES "projects" ("id")
);
INSERT INTO secret_names VALUES(1,1,'API_TOKEN_PRODUCTION','["api"]',NULL,'2026-12-01 14:23:11.607777','2026-12-01 14:23:11.607777');
INSERT INTO secret_names VALUES(2,1,'DATABASE_URL','["api"]',NULL,'2026-12-01 14:23:11.608439','2026-12-01 14:23:11.608439');
INSERT INTO secret_names VALUES(3,1,'REGISTRY_PASSWORD','["api","blog","web · production","web · staging"]',NULL,'2026-12-01 14:23:11.609041','2026-12-01 14:23:11.609041');
INSERT INTO secret_names VALUES(4,1,'RAILS_MASTER_KEY','["web · production","web · staging"]',NULL,'2026-12-01 14:23:11.609762','2026-12-01 14:23:11.609762');
CREATE TABLE IF NOT EXISTS "sessions" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "user_id" integer NOT NULL, "ip_address" varchar, "user_agent" varchar, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, CONSTRAINT "fk_rails_758836b4f0"
FOREIGN KEY ("user_id")
  REFERENCES "users" ("id")
);
CREATE TABLE IF NOT EXISTS "schema_migrations" ("version" varchar NOT NULL PRIMARY KEY);
INSERT INTO schema_migrations VALUES('20261130120000');
INSERT INTO schema_migrations VALUES('20261128120000');
INSERT INTO schema_migrations VALUES('20261125171433');
CREATE TABLE IF NOT EXISTS "ar_internal_metadata" ("key" varchar NOT NULL PRIMARY KEY, "value" varchar, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
INSERT INTO ar_internal_metadata VALUES('environment','test','2026-12-01 14:23:10.385605','2026-12-01 14:23:10.385606');
INSERT INTO ar_internal_metadata VALUES('schema_sha1','7c73ee122d1ebd8fc22fa0b78e20ca1f93405989','2026-12-01 14:23:10.385991','2026-12-01 14:23:10.385991');
PRAGMA writable_schema=ON;
CREATE TABLE IF NOT EXISTS sqlite_sequence(name,seq);
DELETE FROM sqlite_sequence;
INSERT INTO sqlite_sequence VALUES('agent_tokens',0);
INSERT INTO sqlite_sequence VALUES('apps',4);
INSERT INTO sqlite_sequence VALUES('assignments',7);
INSERT INTO sqlite_sequence VALUES('deploys',1);
INSERT INTO sqlite_sequence VALUES('events',2);
INSERT INTO sqlite_sequence VALUES('placements',0);
INSERT INTO sqlite_sequence VALUES('releases',5);
INSERT INTO sqlite_sequence VALUES('secret_names',4);
INSERT INTO sqlite_sequence VALUES('sessions',0);
INSERT INTO sqlite_sequence VALUES('users',1);
INSERT INTO sqlite_sequence VALUES('accounts',1);
INSERT INTO sqlite_sequence VALUES('projects',1);
INSERT INTO sqlite_sequence VALUES('servers',5);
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
