#!/bin/sh
# A hot standby of the primary: copy it once with pg_basebackup (which writes
# standby.signal and the connection to follow), then run Postgres read-only.
set -eu
if [ ! -s "$PGDATA/PG_VERSION" ]; then
  mkdir -p "$PGDATA" && chown postgres:postgres "$PGDATA" && chmod 700 "$PGDATA"
  until gosu postgres pg_basebackup -R -X stream -D "$PGDATA" \
      -d "host=$PRIMARY_HOST port=5432 user=replicator password=$REPLICATION_PASSWORD"; do
    echo "waiting for the primary at $PRIMARY_HOST"
    rm -rf "${PGDATA:?}"/*
    sleep 5
  done
fi
exec docker-entrypoint.sh postgres -c hot_standby=on
