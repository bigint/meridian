ALTER TABLE projects ADD COLUMN deploy_mode varchar DEFAULT 'ci' NOT NULL;
ALTER TABLE apps ADD COLUMN config_files json DEFAULT '{}' NOT NULL;
ALTER TABLE apps ADD COLUMN redeploys integer DEFAULT 0 NOT NULL;
-- Every project resyncs once, so each app gets its config text: Sync skips a
-- head it has already synced, and a quiet repo would leave config_files '{}'.
UPDATE projects SET last_synced_sha = NULL;
CREATE TABLE "secret_values" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "project_id" integer NOT NULL REFERENCES "projects" ("id") ON DELETE CASCADE, "name" varchar NOT NULL, "nonce" blob NOT NULL, "ciphertext" blob NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX "index_secret_values_on_project_id_and_name" ON "secret_values" ("project_id", "name");
-- project_id has no foreign key on purpose: a deleted project's reports outlive
-- it, so removal can tell the project is gone.
CREATE TABLE "unit_reports" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "server_id" integer NOT NULL REFERENCES "servers" ("id") ON DELETE CASCADE, "project_id" integer NOT NULL, "unit_key" varchar NOT NULL, "version" varchar NOT NULL, "fingerprint" varchar NOT NULL, "status" varchar NOT NULL, "error" varchar, "reported_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX "index_unit_reports_on_server_id_and_unit_key" ON "unit_reports" ("server_id", "unit_key");
CREATE INDEX "index_unit_reports_on_project_id_and_unit_key" ON "unit_reports" ("project_id", "unit_key");
