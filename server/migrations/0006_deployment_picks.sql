-- picked: nodes is a pick of the user's, not the service's nodes as they
-- were. A pick only becomes the service's nodes once its deployment goes
-- live, so until then the deployment that replaces it takes it over.
ALTER TABLE deployments ADD COLUMN picked BOOLEAN NOT NULL DEFAULT FALSE;
