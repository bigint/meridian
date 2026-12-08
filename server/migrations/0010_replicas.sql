-- More than one Meridian may serve the same records. Each says where its
-- peers reach it, and which agents' live lines it holds, so a replica whose
-- browser wants an agent's live data asks the replica that has its line.
CREATE TABLE replicas (
  id UUID PRIMARY KEY,
  url TEXT NOT NULL,
  seen_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE agent_lines (
  server_id UUID PRIMARY KEY REFERENCES servers (id) ON DELETE CASCADE,
  replica_id UUID NOT NULL,
  at TIMESTAMPTZ NOT NULL
);

-- What the last Cloudflare pass found, for every replica's settings page:
-- only the leader runs the pass.
CREATE TABLE cloudflare_status (
  id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
  status JSONB NOT NULL,
  at TIMESTAMPTZ NOT NULL
);
