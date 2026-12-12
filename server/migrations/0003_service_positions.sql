-- Where a service's card sits on its project's canvas, in the canvas's
-- pixels. A service with none is laid out by the page. Nothing that runs
-- reads it, so the change feed doesn't hear it.
CREATE TABLE service_positions (
  service_id UUID PRIMARY KEY REFERENCES services (id) ON DELETE CASCADE,
  x INTEGER NOT NULL,
  y INTEGER NOT NULL
);
