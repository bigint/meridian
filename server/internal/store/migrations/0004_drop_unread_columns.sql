-- Columns Meridian wrote and never read: where and with what a session
-- signed in, and when a placement or a unit report was last written.
ALTER TABLE sessions DROP COLUMN ip_address;
ALTER TABLE sessions DROP COLUMN user_agent;
ALTER TABLE placements DROP COLUMN observed_at;
ALTER TABLE unit_reports DROP COLUMN reported_at;
