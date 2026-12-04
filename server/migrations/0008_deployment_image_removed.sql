-- A builder's registry keeps only the images Meridian may still deploy.
-- image_removed_at: when Meridian gave a deployment's image up, handing it to
-- its builder to delete; from then on it no longer deploys. Set on every
-- deployment with that image, a rollback's or a redeploy's included.
-- image_pruned_at: when the builder said the image is gone from its registry.
ALTER TABLE deployments ADD COLUMN image_removed_at TIMESTAMPTZ;
ALTER TABLE deployments ADD COLUMN image_pruned_at TIMESTAMPTZ;
