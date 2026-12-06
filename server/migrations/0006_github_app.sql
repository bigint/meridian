-- GitHub through a GitHub App instead of a personal access token: the App
-- Meridian made from its manifest, its private key and webhook secret
-- sealed in global_secrets. The token is gone.
DELETE FROM global_secrets WHERE name = 'github_token';
ALTER TABLE global_secrets DROP CONSTRAINT global_secrets_name_check;
ALTER TABLE global_secrets ADD CONSTRAINT global_secrets_name_check
  CHECK (name IN ('cloudflare_api_token', 'github_app_key', 'github_webhook_secret'));

-- The one GitHub App: GitHub's id and slug for it, its name and page, the
-- account that owns it, and the address GitHub sends its webhooks to.
CREATE TABLE github_app (
  id BIGINT PRIMARY KEY CHECK (id = 1),
  app_id BIGINT NOT NULL,
  slug TEXT NOT NULL CHECK (slug <> ''),
  name TEXT NOT NULL CHECK (name <> ''),
  html_url TEXT NOT NULL CHECK (html_url <> ''),
  owner TEXT NOT NULL CHECK (owner <> ''),
  webhook_url TEXT NOT NULL CHECK (webhook_url <> ''),
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);
