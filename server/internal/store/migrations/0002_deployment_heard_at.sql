-- When a builder last posted to a building deployment, log or heartbeat: a
-- build not heard from for a while has lost its builder.
ALTER TABLE deployments ADD COLUMN heard_at datetime(6);
