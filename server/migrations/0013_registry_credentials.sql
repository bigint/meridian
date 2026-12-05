-- The credentials an image service's image is pulled with from a private
-- registry: Meridian reads the tag's digest with them, and every node pulls
-- with them. The password, or token, is sealed for its service; the API
-- never answers with it.
CREATE TABLE registry_credentials (
  service_id BIGINT PRIMARY KEY REFERENCES services (id) ON DELETE CASCADE,
  username TEXT NOT NULL CHECK (username <> ''),
  password BYTEA NOT NULL CHECK (octet_length(password) >= 28),
  updated_at TIMESTAMPTZ NOT NULL
);
