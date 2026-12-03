-- Whether a deployment's build log lost its start to the cap on what a
-- deployment keeps: once cut, it stays cut.
ALTER TABLE deployments ADD COLUMN build_log_cut boolean NOT NULL DEFAULT 0;

-- The deployment a container runs, from the meridian.deployment label Kaji
-- sets on it. NULL for containers without it, or from agents that don't
-- send it. No foreign key: a container can outlive its deployment's row.
ALTER TABLE placements ADD COLUMN deployment_id integer;
