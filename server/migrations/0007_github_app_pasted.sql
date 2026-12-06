-- The GitHub App is made by hand on GitHub and its keys pasted into
-- Settings. Its webhook always sends to MERIDIAN_URL's /hooks/github, so
-- there is no address to keep.
ALTER TABLE github_app DROP COLUMN webhook_url;
