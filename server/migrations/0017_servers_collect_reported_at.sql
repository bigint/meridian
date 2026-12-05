-- When a server's collect pipeline last reported was kept with each report
-- but never read.
ALTER TABLE servers DROP COLUMN collect_reported_at;
