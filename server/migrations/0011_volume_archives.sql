-- A volume on its way to a new node waits on the disk of the replica the old
-- node sent it to. Every replica reads here whether it has arrived, and which
-- replica to fetch it from.
CREATE TABLE volume_archives (
  deployment_id UUID PRIMARY KEY REFERENCES deployments (id) ON DELETE CASCADE,
  replica_id UUID NOT NULL,
  at TIMESTAMPTZ NOT NULL
);
