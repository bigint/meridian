-- A value a row doesn't have is NULL, never an empty string.
ALTER TABLE users ALTER COLUMN name DROP NOT NULL, ALTER COLUMN name DROP DEFAULT;
UPDATE users SET name = NULLIF(btrim(name), '');
ALTER TABLE users ADD CHECK (name <> '');

ALTER TABLE deployments
  ALTER COLUMN commit_sha DROP NOT NULL, ALTER COLUMN commit_sha DROP DEFAULT,
  ALTER COLUMN commit_message DROP NOT NULL, ALTER COLUMN commit_message DROP DEFAULT,
  ALTER COLUMN image DROP NOT NULL, ALTER COLUMN image DROP DEFAULT;
UPDATE deployments SET
  commit_sha = NULLIF(commit_sha, ''),
  commit_message = NULLIF(commit_message, ''),
  image = NULLIF(image, '');
ALTER TABLE deployments
  ADD CHECK (commit_sha <> ''),
  ADD CHECK (commit_message <> ''),
  ADD CHECK (image <> '');

UPDATE placements SET
  service = NULLIF(service, ''),
  image = NULLIF(image, ''),
  version = NULLIF(version, ''),
  state = NULLIF(state, ''),
  health = NULLIF(health, '');
ALTER TABLE placements
  ADD CHECK (service <> ''),
  ADD CHECK (image <> ''),
  ADD CHECK (version <> ''),
  ADD CHECK (state <> ''),
  ADD CHECK (health <> '');
