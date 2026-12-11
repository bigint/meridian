
# --- control: Meridian, Postgres for its records, ClickHouse for its history --

POSTGRES_IMAGE=postgres:18@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328
CLICKHOUSE_IMAGE=clickhouse/clickhouse-server:25.8@sha256:0152dd511befe6a2c2ef53e930726179669b08116da78500b37c51c96ff5ee77
POSTGRES_ENV=$ETC_DIR/postgres.env
CLICKHOUSE_ENV=$ETC_DIR/clickhouse.env
CLICKHOUSE_XML=$ETC_DIR/clickhouse.xml
BACKUP_DIR=/var/lib/meridian/backups
# The tables ClickHouse logs itself into: Meridian turns them all off.
CLICKHOUSE_LOGS='query_log query_thread_log query_views_log query_metric_log part_log text_log trace_log metric_log asynchronous_metric_log error_log processors_profile_log asynchronous_insert_log opentelemetry_span_log crash_log backup_log blob_storage_log s3queue_log iceberg_metadata_log'

# Meridian serves port 80, on 127.0.0.1.
check_ports() {
  [ -z "$(docker ps -aq --filter 'name=^meridian$')" ] || return 0
  in_use="$(ss -Hltnp "sport = :80")"
  [ -z "$in_use" ] || die "port 80 is taken, and Meridian serves it: $in_use"
}

run_postgres() {
  step "Postgres"
  pull "$POSTGRES_IMAGE"
  if docker volume inspect meridian_postgres >/dev/null 2>&1 && [ -z "$(setting POSTGRES_PASSWORD "$POSTGRES_ENV")" ]; then
    die "the meridian_postgres volume holds the records, but its password in $POSTGRES_ENV is gone: restore that file, then run this again"
  fi
  save POSTGRES_USER meridian "$POSTGRES_ENV"
  save POSTGRES_DB meridian "$POSTGRES_ENV"
  save MERIDIAN_DATABASE_URL "postgres://meridian:$(password POSTGRES_PASSWORD "$POSTGRES_ENV")@meridian-postgres:5432/meridian"
  unit postgres meridian-postgres --stop 60 -- --network meridian-control --env-file "$POSTGRES_ENV" \
    --shm-size 256m -v meridian_postgres:/var/lib/postgresql "$POSTGRES_IMAGE"
  i=0
  until docker exec meridian-postgres pg_isready -q -U meridian -d meridian 2>/dev/null; do
    i=$((i + 1))
    [ $i -lt 60 ] || die "Postgres didn't start: journalctl -u meridian-postgres"
    sleep 1
  done
}

run_clickhouse() {
  step "ClickHouse"
  pull "$CLICKHOUSE_IMAGE"
  save CLICKHOUSE_USER meridian "$CLICKHOUSE_ENV"
  save CLICKHOUSE_DB meridian "$CLICKHOUSE_ENV"
  save MERIDIAN_CLICKHOUSE_URL http://meridian-clickhouse:8123
  save MERIDIAN_CLICKHOUSE_USER meridian
  save MERIDIAN_CLICKHOUSE_PASSWORD "$(password CLICKHOUSE_PASSWORD "$CLICKHOUSE_ENV")"
  save MERIDIAN_CLICKHOUSE_DB meridian
  # Quiet logs, no system log tables, 256 MiB caches and small thread
  # pools: its defaults are sized for a cluster with gigabytes to spare.
  {
    printf '%s\n' '<clickhouse>' '  <logger><level>warning</level></logger>'
    for log in $CLICKHOUSE_LOGS; do
      printf '  <%s remove="1"/>\n' "$log"
    done
    printf '%s\n' '  <mark_cache_size>268435456</mark_cache_size>' \
      '  <index_mark_cache_size>268435456</index_mark_cache_size>' \
      '  <primary_index_cache_size>268435456</primary_index_cache_size>' \
      '  <uncompressed_cache_size>0</uncompressed_cache_size>' \
      '  <background_schedule_pool_size>16</background_schedule_pool_size>' \
      '  <background_fetches_pool_size>1</background_fetches_pool_size>' \
      '  <background_message_broker_schedule_pool_size>1</background_message_broker_schedule_pool_size>' \
      '  <background_buffer_flush_schedule_pool_size>1</background_buffer_flush_schedule_pool_size>' \
      '  <background_distributed_schedule_pool_size>1</background_distributed_schedule_pool_size>' \
      '  <background_move_pool_size>1</background_move_pool_size>' \
      '</clickhouse>'
  } >"$CLICKHOUSE_XML"
  chmod 0644 "$CLICKHOUSE_XML"
  # Half the machine's memory: without a limit it takes the whole host's.
  memory="$(awk '/^MemTotal:/ { print int($2 / 2) "k" }' /proc/meminfo)"
  unit clickhouse meridian-clickhouse --stop 60 -- --network meridian-control --env-file "$CLICKHOUSE_ENV" \
    --memory "$memory" --ulimit nofile=262144:262144 -v meridian_clickhouse:/var/lib/clickhouse \
    -v "$CLICKHOUSE_XML:/etc/clickhouse-server/config.d/meridian.xml:ro" "$CLICKHOUSE_IMAGE"
  i=0
  until docker exec meridian-clickhouse wget -qO- http://127.0.0.1:8123/ping >/dev/null 2>&1; do
    i=$((i + 1))
    [ $i -lt 90 ] || die "ClickHouse didn't start: journalctl -u meridian-clickhouse"
    sleep 1
  done
}

# dump_records: backs up the records before a new Meridian migrates them,
# keeping the newest five.
dump_records() {
  mkdir -p "$BACKUP_DIR"
  backup="$BACKUP_DIR/meridian-$(date -u +%Y%m%dT%H%M%SZ).dump"
  if ! docker exec meridian-postgres pg_dump -U meridian -Fc meridian >"$backup"; then
    rm -f "$backup"
    die "can't back up the records before the upgrade: journalctl -u meridian-postgres"
  fi
  # shellcheck disable=SC2012 # the installer names these files
  ls -1t "$BACKUP_DIR"/meridian-*.dump | tail -n +6 | xargs -r rm -f --
  say "Records backed up to $backup"
}

control() {
  step "Meridian: keys"
  [ -n "$(setting MERIDIAN_SECRET_KEY)" ] || save MERIDIAN_SECRET_KEY "$(openssl rand -hex 64)"
  if [ -z "$(setting MERIDIAN_SECRETS_KEY)" ]; then
    # A new key can't open the secrets the records already hold.
    ! docker volume inspect meridian_postgres >/dev/null 2>&1 ||
      die "the meridian_postgres volume holds the records, but MERIDIAN_SECRETS_KEY in $ENV_FILE is gone: restore it from that file's backup, then run this again"
    save MERIDIAN_SECRETS_KEY "$(openssl rand -base64 32)"
  fi
  [ -z "$url" ] || save MERIDIAN_URL "$url"
  [ -n "$(setting MERIDIAN_URL)" ] ||
    die "--url is required: the HTTPS address in front of 127.0.0.1:80 on this server (a Cloudflare Tunnel or another proxy)"
  join_url="$(setting MERIDIAN_URL)"

  pull "$MERIDIAN_IMAGE"
  docker network inspect meridian-control >/dev/null 2>&1 || docker network create meridian-control >/dev/null
  run_postgres
  run_clickhouse
  step "Meridian"
  running="$(docker inspect -f '{{.Image}}' meridian 2>/dev/null || true)"
  if [ -n "$running" ] && [ "$running" != "$(docker image inspect -f '{{.Id}}' "$MERIDIAN_IMAGE")" ]; then
    dump_records
  fi
  unit server meridian --wants meridian-postgres.service --wants meridian-clickhouse.service --stop 30 -- --network meridian-control -p 127.0.0.1:80:80 \
    --env-file "$ENV_FILE" "$MERIDIAN_IMAGE"
  i=0
  until curl -s -o /dev/null --max-time 2 http://127.0.0.1/; do
    i=$((i + 1))
    [ $i -lt 120 ] || die "Meridian didn't start: journalctl -u meridian-server${backup:+. The records from before the upgrade are in $backup}"
    sleep 1
  done
  # The control server joins its own Meridian, like any other server.
  if [ -z "$(setting MERIDIAN_TOKEN)" ]; then
    token="$(docker exec meridian meridian join-token --roles "$roles")" || die "can't make this server's join token"
  fi
}
