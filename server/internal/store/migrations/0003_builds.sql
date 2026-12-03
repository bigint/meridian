-- A server's role: '' (none), 'node' (Kaji deploys to it) or 'build' (it
-- builds images). The one build server carries the SSH settings Meridian
-- reaches it with, and the host key the first build pinned.
ALTER TABLE servers ADD COLUMN role TEXT NOT NULL DEFAULT '' CHECK (role IN ('', 'node', 'build'));
ALTER TABLE servers ADD COLUMN ssh_address TEXT;
ALTER TABLE servers ADD COLUMN ssh_user TEXT;
ALTER TABLE servers ADD COLUMN ssh_port INTEGER;
ALTER TABLE servers ADD COLUMN ssh_host_key TEXT;
ALTER TABLE apps ADD COLUMN build_on_push BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE apps ADD COLUMN deploy_on_push BOOLEAN NOT NULL DEFAULT 0;
-- When a roll back turned deploy_on_push off; NULL when it is on, or was
-- turned off by hand.
ALTER TABLE apps ADD COLUMN deploy_paused_at datetime(6);
-- Why Meridian can't build the app now, such as its source repo being
-- unreadable; NULL when nothing stops it.
ALTER TABLE apps ADD COLUMN build_problem TEXT;
-- Secrets of Meridian itself, no project's: sealed with the AAD
-- "global/<name>", so none opens as a project's value.
CREATE TABLE "global_secrets" ("name" TEXT PRIMARY KEY NOT NULL, "nonce" blob NOT NULL, "ciphertext" blob NOT NULL, "updated_at" datetime(6) NOT NULL);
-- One image built from one commit for one project. image is the repository
-- without a tag; two projects building one image each have their own builds.
CREATE TABLE "builds" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "project_id" integer NOT NULL REFERENCES "projects" ("id") ON DELETE CASCADE, "source_repo" varchar NOT NULL, "commit_sha" varchar NOT NULL, "image" varchar NOT NULL, "tag" varchar NOT NULL, "status" varchar DEFAULT 'queued' NOT NULL CHECK (status IN ('queued', 'building', 'pushed', 'failed', 'cancelled')), "error" varchar, "log" TEXT NOT NULL DEFAULT '', "created_at" datetime(6) NOT NULL, "started_at" datetime(6), "finished_at" datetime(6), UNIQUE ("project_id", "image", "commit_sha"));
CREATE INDEX "index_builds_on_status_and_created_at" ON "builds" ("status", "created_at");
