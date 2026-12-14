-- Meridian no longer talks to Cloudflare or runs its tunnel: domains point at
-- its own edge. The records and the tunnel Meridian made at Cloudflare stay
-- there, for their owner to delete.
DROP TABLE tunnel_connectors;
DROP TABLE tunnel_reports;
DROP TABLE tunnel;
DROP TABLE dns_records;
DROP TABLE cloudflare_status;
DROP TABLE cloudflare;

DELETE FROM global_secrets WHERE name = 'cloudflare_api_token';
ALTER TABLE global_secrets DROP CONSTRAINT global_secrets_name_check;
ALTER TABLE global_secrets ADD CONSTRAINT global_secrets_name_check
  CHECK (name IN ('github_app_key', 'github_webhook_secret', 'acme_account_key'));
