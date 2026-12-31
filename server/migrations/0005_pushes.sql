-- Pushes GitHub sent that haven't been answered yet: each is kept before
-- GitHub hears it was taken, and deleted once every service it moves has been
-- looked at, so a restart or a GitHub outage loses none. Answered oldest
-- first; next_try_at is later than received_at after a failure.
CREATE TABLE pushes (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  repo TEXT NOT NULL,
  branch TEXT NOT NULL,
  before TEXT NOT NULL,
  after TEXT NOT NULL,
  message TEXT NOT NULL,
  tries INTEGER NOT NULL DEFAULT 0 CHECK (tries >= 0),
  received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  next_try_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
