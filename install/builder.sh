
BUILDKIT_IMAGE=moby/buildkit:v0.35.2@sha256:806a47f64ca083ba5729962932a9a5221cce2caf09948e20e671161835091f0c
REGISTRY_IMAGE=registry:3@sha256:b16f50434f3fc0f545c4b340b166b0d80f229c027859729bff1407396d006586
REGISTRY_PORT=5000
REGISTRY_DIR=/var/lib/meridian/registry
# A push holds this lock shared; the registry's garbage collector holds it
# alone, so it never runs during a push.
REGISTRY_LOCK=/var/lib/meridian/registry.lock
BUILDKIT_HOST=unix:///run/buildkit/buildkitd.sock

# build_guard: a command that waits up to half a minute for meridian-node's
# rules that keep builds off the server and every private address: its
# first and last. In a unit, $$ is $.
# shellcheck disable=SC2016 # the unit's shell expands it
build_guard() {
  printf '%s' "/bin/sh -c 'i=0; until $DOCKER exec meridian-node /bin/sh -c \"" \
    'iptables -w 10 -t raw -C PREROUTING -j MERIDIAN-PREROUTING && ' \
    'iptables -w 10 -t raw -C MERIDIAN-PREROUTING -d 169.254.0.0/16 -i meridian-build -j DROP && ' \
    'iptables -w 10 -t filter -C INPUT -j MERIDIAN-INPUT && ' \
    'iptables -w 10 -t filter -C MERIDIAN-INPUT -i meridian-build -j DROP' \
    '" >/dev/null 2>&1; do i=$$((i + 1)); [ $$i -lt 30 ] || ' \
    '{ echo "not building: the firewall rules for builds are missing; meridian-node sets them once it reaches Meridian" >&2; exit 1; }; ' \
    "sleep 1; done'"
}

# buildkit_limits: sets limits, BuildKit's share of the machine: a quarter
# of its memory and processors stays for what else it runs. Swap still
# helps a small server. Docker refuses --cpus where the kernel has no
# quotas, as in some LXC containers.
buildkit_limits() {
  limits="--memory $(awk '/^MemTotal:/ { print int($2 * 3 / 4 / 1024) "m" }' /proc/meminfo)"
  [ "$(docker info -f '{{.CPUCfsQuota}}' 2>/dev/null)" = true ] || return 0
  hundredths=$(($(nproc) * 75))
  limits="$limits --cpus $((hundredths / 100)).$(printf '%02d' $((hundredths % 100)))"
}

# keep_free: the disk space, in MB, that BuildKit's cache leaves free: a
# fifth of Docker's disk, at most 10 GB.
keep_free() {
  df -Pk "$(docker info -f '{{.DockerRootDir}}')" |
    awk 'NR == 2 { free = int($2 * 1024 / 5 / 1000000); print (free > 10000 ? 10000 : free) }'
}

builder() {
  step "Builder"
  pull "$BUILDKIT_IMAGE" "$REGISTRY_IMAGE" "$BUILDER_IMAGE"
  mkdir -p "$REGISTRY_DIR"
  touch "$REGISTRY_LOCK"
  chgrp "$UNPRIVILEGED" "$REGISTRY_LOCK"
  chmod 0640 "$REGISTRY_LOCK"
  # Builds run on a network of their own, which meridian-node keeps off
  # every private address, so BuildKit asks public resolvers.
  docker network inspect meridian-build >/dev/null 2>&1 ||
    docker network create -o com.docker.network.bridge.name=meridian-build meridian-build >/dev/null ||
    die "can't make Docker network meridian-build: docker network ls"
  # BuildKit listens only on its socket, in a volume meridian-builder
  # shares. Its cache stays under 10 GB, and shrinks to 2 GB to keep disk
  # space free.
  buildkit_limits
  free="$(keep_free)"
  # shellcheck disable=SC2086 # a list of flags
  unit buildkitd meridian-buildkitd -- --privileged --network meridian-build --dns 1.1.1.1 --dns 9.9.9.9 $limits \
    -v meridian_buildkit:/var/lib/buildkit -v meridian_buildkit_run:/run/buildkit \
    "$BUILDKIT_IMAGE" --addr "$BUILDKIT_HOST" --group "$UNPRIVILEGED" \
    --oci-worker-gc-keepstorage "2000,${free:-0},10000"
  # meridian-builder pushes on loopback; nodes pull at the private address.
  # The registry deletes the tags meridian-builder lets go of, and keeps no
  # blob cache, which would go on trusting layers the collector deleted.
  set -- -p "127.0.0.1:$REGISTRY_PORT:5000"
  [ -z "$private_address" ] || set -- "$@" -p "$private_address:$REGISTRY_PORT:5000"
  unit registry meridian-registry -- "$@" \
    -e REGISTRY_STORAGE_DELETE_ENABLED=true \
    -e REGISTRY_STORAGE_CACHE_BLOBDESCRIPTOR=none \
    -v "$REGISTRY_DIR:/var/lib/registry" "$REGISTRY_IMAGE"
  unit builder meridian-builder --wants meridian-buildkitd.service --wants meridian-node.service \
    --pre "$(dns_ready)" --need "$(build_guard)" --stop 30 -- --network host --env-file "$CLIENT_ENV" \
    -e BUILDKIT_HOST="$BUILDKIT_HOST" -e MERIDIAN_REGISTRY="127.0.0.1:$REGISTRY_PORT" \
    -e MERIDIAN_REGISTRY_LOCK=/run/meridian/registry.lock \
    -v meridian_buildkit_run:/run/buildkit -v "$REGISTRY_LOCK:/run/meridian/registry.lock:ro" \
    "$BUILDER_IMAGE" run
  registry_gc
}

# registry_gc: a daily timer that frees the disk of untagged images, under
# the registry's lock, while the registry runs.
registry_gc() {
  flock="$(command -v flock)"
  gc_service="$(
    printf '[Unit]\nDescription=Meridian: the registry garbage collector\n'
    printf 'After=docker.service meridian-registry.service\nRequires=docker.service\n'
    printf '\n[Service]\nType=oneshot\n'
    printf 'ExecStart=%s -w 3600 -x %s /bin/sh -c '\''%s ps -q --filter name=^/meridian-registry$$ --filter status=running | grep -q . || exit 0; exec %s exec meridian-registry registry garbage-collect --delete-untagged /etc/distribution/config.yml'\''\n' \
      "$flock" "$REGISTRY_LOCK" "$DOCKER" "$DOCKER"
  )"
  gc_timer="$(
    printf '[Unit]\nDescription=Meridian: the registry garbage collector, daily\n'
    printf '\n[Timer]\nOnCalendar=daily\nRandomizedDelaySec=1h\nPersistent=true\n'
    printf '\n[Install]\nWantedBy=timers.target\n'
  )"
  gc_changed=no
  for gc_unit in service timer; do
    file="/etc/systemd/system/meridian-registry-gc.$gc_unit"
    if [ "$gc_unit" = service ]; then text="$gc_service"; else text="$gc_timer"; fi
    if [ "$(cat "$file" 2>/dev/null || true)" != "$text" ]; then
      printf '%s\n' "$text" >"$file"
      chmod 0644 "$file"
      gc_changed=yes
    fi
  done
  [ "$gc_changed" = no ] || systemctl daemon-reload
  systemctl enable meridian-registry-gc.timer >/dev/null 2>&1 || die "can't enable meridian-registry-gc.timer"
  if [ "$gc_changed" = yes ]; then
    systemctl restart meridian-registry-gc.timer
  else
    systemctl start meridian-registry-gc.timer
  fi
}

# no_builder: removes the builder from a server that joined again without
# that role. Its images and cache stay on disk.
no_builder() {
  removed=""
  for gone in meridian-registry-gc.timer meridian-registry-gc.service meridian-builder.service meridian-registry.service meridian-buildkitd.service; do
    [ -f "/etc/systemd/system/$gone" ] || continue
    systemctl disable --now "$gone" >/dev/null 2>&1 || true
    rm -f "/etc/systemd/system/$gone"
    removed="$removed $gone"
  done
  [ -n "$removed" ] || return 0
  systemctl daemon-reload
  docker network rm meridian-build >/dev/null 2>&1 || true
  say "This server is no longer a builder: removed$removed. Its images stay in $REGISTRY_DIR, and BuildKit's cache in the meridian_buildkit volume."
}
