-- Meridian no longer lists a user's sessions, so it no longer keeps the
-- browser and address each one signed in from.
ALTER TABLE sessions DROP COLUMN user_agent;
ALTER TABLE sessions DROP COLUMN ip;
