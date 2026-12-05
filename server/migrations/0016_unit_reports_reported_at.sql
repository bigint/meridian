-- A unit's fingerprint was kept with each report but never read.
ALTER TABLE unit_reports DROP COLUMN fingerprint;

-- When Meridian last took the node's report of each unit, on its own clock.
-- A node reports as it starts applying a unit, and one unit's apply takes
-- at most UNIT_TIMEOUT, so a unit still applying long after it was reported
-- was cut short: the node no longer counts as busy on it.
ALTER TABLE unit_reports ADD COLUMN reported_at TIMESTAMPTZ NOT NULL DEFAULT now();
ALTER TABLE unit_reports ALTER COLUMN reported_at DROP DEFAULT;
