#!/usr/bin/env bash
# Joins three pretend VMs to the Meridian that bin/dev runs, so its pages
# have real servers to show and deploy to:
#
#   dev-builder  Debian 12      --role builder
#   dev-node-1   Ubuntu 24.04   --role node
#   dev-node-2   Debian 12      --role node
#
# Each is a systemd container on the lab network, with its own Docker,
# installed by install.sh exactly as on a real server. They reach bin/dev at
# http://host.docker.internal:3000, so run bin/dev first. The agent, Kaji and
# Torii images are built from this checkout and served by the lab registry.
#
# Running it again replaces the boxes; remove the old ones from Servers
# first. SKIP_BUILD=1 reuses the images from the last run.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
NET=meridian-install
REGISTRY=meridian-install-registry
PORT=5557
TAG=dev
IMAGES="$REGISTRY:5000"
MERIDIAN="http://host.docker.internal:3000"
DATA_DIR="$ROOT/storage/dev"

fail() { echo "dev servers: FAIL: $*" >&2; exit 1; }
step() { echo "== $*"; }
command -v docker >/dev/null || fail "docker is not installed"
curl -fsS -o /dev/null http://localhost:3000/up || fail "bin/dev isn't answering on http://localhost:3000"

step "Network $NET and registry $REGISTRY"
docker network inspect "$NET" >/dev/null 2>&1 || docker network create "$NET" >/dev/null
if ! docker inspect "$REGISTRY" >/dev/null 2>&1; then
  docker run -d --name "$REGISTRY" --network "$NET" -p "127.0.0.1:$PORT:5000" registry:3 >/dev/null
fi

if [ "${SKIP_BUILD:-}" != 1 ]; then
  step "Build and push meridian-agent, meridian-torii, meridian-kaji"
  build() { # NAME CONTEXT
    docker build -q --build-arg "VERSION=$TAG" -t "127.0.0.1:$PORT/$1:$TAG" "$2" >/dev/null || fail "build $1"
    docker push -q "127.0.0.1:$PORT/$1:$TAG" >/dev/null || fail "push $1"
  }
  build meridian-agent "$ROOT/agent"
  build meridian-torii "$ROOT/torii"
  build meridian-kaji "$ROOT/kaji"
fi

step "Boxes"
docker build -q -t meridian-install-box:debian12 --build-arg BASE=debian:12 "$ROOT/lab/install" >/dev/null
docker build -q -t meridian-install-box:ubuntu2404 --build-arg BASE=ubuntu:24.04 "$ROOT/lab/install" >/dev/null
gateway="$(docker network inspect -f '{{(index .IPAM.Config 0).Gateway}}' "$NET")"
[ -n "$gateway" ] || fail "$NET has no gateway"

# box NAME IMAGE ROLE: a fresh box, joined to bin/dev's Meridian as ROLE.
box() {
  local b="$1" image="$2" role="$3" token
  docker rm -f -v "$b" >/dev/null 2>&1 || true
  docker run -d --name "$b" --hostname "$b" --network "$NET" --privileged --cgroupns=private \
    --tmpfs /run --tmpfs /run/lock -v /var/lib/docker "$image" >/dev/null
  local deadline=$((SECONDS + 60))
  until docker exec "$b" systemctl is-system-running 2>/dev/null | grep -qE 'running|degraded'; do
    [ $SECONDS -lt $deadline ] || fail "$b: systemd did not come up"
    sleep 1
  done
  # The box's nested containers resolve names through the network's gateway.
  jq --arg dns "$gateway" '.dns = [$dns]' "$ROOT/lab/install/daemon.json" >"/tmp/daemon-$b.json"
  docker cp "/tmp/daemon-$b.json" "$b:/etc/docker/daemon.json"
  docker cp "$ROOT/install.sh" "$b:/root/install.sh"
  token="$(cd "$ROOT/server" && MERIDIAN_DATA_DIR="$DATA_DIR" go run ./cmd/meridian join-token --roles "$role")" ||
    fail "join-token for $b"
  step "Install $b: $role"
  docker exec "$b" env MERIDIAN_IMAGES="$IMAGES" sh /root/install.sh --version "$TAG" \
    --role "$role" --join "$MERIDIAN" --token "$token" >"/tmp/install-$b.log" 2>&1 ||
    { tail -40 "/tmp/install-$b.log" >&2; fail "install.sh on $b"; }
}

box dev-builder meridian-install-box:debian12 builder
box dev-node-1 meridian-install-box:ubuntu2404 node
box dev-node-2 meridian-install-box:debian12 node

echo "dev servers: ok. Open http://localhost:3000/servers"
