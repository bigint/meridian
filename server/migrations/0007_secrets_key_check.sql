-- A value sealed with MERIDIAN_SECRETS_KEY when Meridian first starts with
-- it, so a later start with another key is refused instead of every secret
-- quietly failing to open.
ALTER TABLE account ADD COLUMN secrets_key_check BYTEA;
