-- How many builds a builder runs at once.
ALTER TABLE servers ADD COLUMN build_concurrency INTEGER NOT NULL DEFAULT 1 CHECK (build_concurrency >= 1);
