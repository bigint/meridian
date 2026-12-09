-- Wrong passwords by email address, so every replica refuses an address that
-- has had too many in a short time.
CREATE TABLE sign_in_failures (
  email_address TEXT PRIMARY KEY,
  failures INTEGER NOT NULL CHECK (failures > 0),
  first_at TIMESTAMPTZ NOT NULL
);
