
POSTGRES_IMAGE=postgres:18@sha256:6ffe8a1f493d046f17c6ba72238347d9b9c63bf90d1dd385ecee394942eaf8bc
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
  wait_for 60 docker exec meridian-postgres pg_isready -q -U meridian -d meridian ||
    die "Postgres didn't start: journalctl -u meridian-postgres"
}

run_clickhouse() {
  step "ClickHouse"
  pull "$CLICKHOUSE_IMAGE"
  save CLICKHOUSE_USER meridian "$CLICKHOUSE_ENV"
  save CLICKHOUSE_DB meridian "$CLICKHOUSE_ENV"
  save MERIDIAN_CLICKHOUSE_URL http://meridian-clickhouse:8123
  save MERIDIAN_CLICKHOUSE_USER meridian
  save MERIDIAN_CLICKHOUSE_PASSWORD "$(password CLICKHOUSE_PASSWORD "$CLICKHOUSE_ENV")"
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
  wait_for 90 docker exec meridian-clickhouse wget -qO- http://127.0.0.1:8123/ping ||
    die "ClickHouse didn't start: journalctl -u meridian-clickhouse"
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

# last_meridian: sets old_image, the id of the image Meridian last ran, and
# old_release, its tag. Its container is gone while it is stopped or fails
# to start, so its unit says too. Called before a pull moves the tag and
# before the unit is written again.
last_meridian() {
  old_ref="$(sed -n 's/^ExecStart=.* //p' /etc/systemd/system/meridian-server.service 2>/dev/null || true)"
  old_image="$(docker inspect -f '{{.Image}}' meridian 2>/dev/null || docker image inspect -f '{{.Id}}' "$old_ref" 2>/dev/null || true)"
  old_release="${old_ref#"$IMAGES/meridian:"}"
  old_release="${old_release%@*}"
}

# go_back: how to return to the release from before a new Meridian that
# didn't start, for its message. The dump goes back too: an older release
# may not read records a newer one changed.
go_back() {
  if [ -z "$backup" ]; then
    say "To go back to the release from before, see https://meridian.yoginth.com/docs/self-host/upgrades#go-back"
    return
  fi
  case "$old_release" in '' | latest) old_release="<the release from before>" ;; esac
  say "To go back to $old_release and the records from before the upgrade, run as root:"
  say ""
  say "  systemctl stop meridian-server"
  say "  docker exec meridian-postgres dropdb -U meridian meridian"
  say "  docker exec meridian-postgres createdb -U meridian meridian"
  say "  docker exec -i meridian-postgres pg_restore -U meridian -d meridian < $backup"
  say "  curl -fsSL https://github.com/bigint/meridian/releases/download/$old_release/install.sh | sh -s -- --version $old_release"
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
    die "--url is required: the HTTPS address in front of 127.0.0.1:80 on this server (a reverse proxy, or a tunnel such as Tailscale Serve)"
  join_url="$(setting MERIDIAN_URL)"

  had_records=no
  ! docker volume inspect meridian_postgres >/dev/null 2>&1 || had_records=yes
  docker network inspect meridian-control >/dev/null 2>&1 || docker network create meridian-control >/dev/null
  run_postgres
  run_clickhouse
  step "Meridian"
  if [ "$had_records" = yes ] && [ "$old_image" != "$(docker image inspect -f '{{.Id}}' "$MERIDIAN_IMAGE")" ]; then
    dump_records
  fi
  unit server meridian --wants meridian-postgres.service --wants meridian-clickhouse.service --stop 30 -- --network meridian-control -p 127.0.0.1:80:80 \
    --env-file "$ENV_FILE" "$MERIDIAN_IMAGE"
  wait_for 120 curl -s -o /dev/null --max-time 2 http://127.0.0.1/ ||
    die "Meridian didn't start: journalctl -u meridian-server
$(go_back)"
  # The control server joins its own Meridian, like any other server.
  if [ -z "$(setting MERIDIAN_TOKEN)" ]; then
    token="$(docker exec meridian meridian join-token --roles "$roles")" || die "can't make this server's join token"
  fi
}
