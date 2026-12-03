-- Meridian makes no domains of its own: a service is served on the domains
-- added to it, in any zone the Cloudflare token can see. The Cloudflare row
-- keeps only the account the tunnel is made in.
CREATE TABLE cloudflare_account (
  id integer PRIMARY KEY CHECK (id = 1),
  account_id text NOT NULL,
  updated_at datetime NOT NULL
);
INSERT INTO cloudflare_account (id, account_id, updated_at)
SELECT id, account_id, updated_at FROM cloudflare;
DROP TABLE cloudflare;
ALTER TABLE cloudflare_account RENAME TO cloudflare;

-- The records of the domains Meridian made go at the next pass.
ALTER TABLE services DROP COLUMN domain;
