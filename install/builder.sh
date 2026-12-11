
# --- builder: BuildKit, a registry and meridian-builder ---------------------

BUILDKIT_IMAGE=moby/buildkit:v0.35.2@sha256:806a47f64ca083ba5729962932a9a5221cce2caf09948e20e671161835091f0c
REGISTRY_IMAGE=registry:3@sha256:66d78699d82f4e3d727920a71d4eea2fca96629a9179a92e3e5374c93283fdf5
REGISTRY_PORT=5000
REGISTRY_DIR=/var/lib/meridian/registry
# A push holds this lock shared; the registry's garbage collector holds it
# alone, so it never runs during a push.
REGISTRY_LOCK=/var/lib/meridian/registry.lock
BUILDKIT_HOST=unix:///run/buildkit/buildkitd.sock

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
  # shares; its cache stays under 10 GB.
  unit buildkitd meridian-buildkitd -- --privileged --network meridian-build --dns 1.1.1.1 --dns 9.9.9.9 \
    -v meridian_buildkit:/var/lib/buildkit -v meridian_buildkit_run:/run/buildkit \
    "$BUILDKIT_IMAGE" --addr "$BUILDKIT_HOST" --group "$UNPRIVILEGED" \
    --oci-worker-gc-keepstorage 2000,0,10000
  # meridian-builder pushes on loopback; nodes pull at the private address.
  # The registry deletes the tags meridian-builder lets go of, and keeps no
  # blob cache, which would go on trusting layers the collector deleted.
  set -- -p "127.0.0.1:$REGISTRY_PORT:5000"
  [ -z "$private_address" ] || set -- "$@" -p "$private_address:$REGISTRY_PORT:5000"
  unit registry meridian-registry -- "$@" \
    -e REGISTRY_STORAGE_DELETE_ENABLED=true \
    -e REGISTRY_STORAGE_CACHE_BLOBDESCRIPTOR=none \
    -v "$REGISTRY_DIR:/var/lib/registry" "$REGISTRY_IMAGE"
  unit builder meridian-builder --wants meridian-buildkitd.service \
    --pre "$(dns_ready)" --stop 30 -- --network host --env-file "$CLIENT_ENV" \
    -e BUILDKIT_HOST="$BUILDKIT_HOST" -e MERIDIAN_REGISTRY="127.0.0.1:$REGISTRY_PORT" \
    -e MERIDIAN_REGISTRY_LOCK=/run/meridian/registry.lock \
    -v meridian_buildkit_run:/run/buildkit -v "$REGISTRY_LOCK:/run/meridian/registry.lock:ro" \
    "$BUILDER_IMAGE" run
  registry_gc
}

# registry_gc: a daily timer that frees the disk of untagged images, under
# the registry's lock, while the registry runs.
registry_gc() {
  flock="$(command -v flock)" || die "Meridian needs flock, from util-linux"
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
