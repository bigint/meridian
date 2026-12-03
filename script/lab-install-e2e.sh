#!/usr/bin/env bash
# Runs install.sh on three pretend VMs, end to end: systemd containers on one
# Docker network, each with its own Docker installed by the installer.
#
#   box-control  Debian 12      --role control,builder
#   box-node-1   Ubuntu 24.04   --role node
#   box-node-2   Debian 12      --role node
#
# The images come from this repository, built here and pushed to a registry
# on the same network (MERIDIAN_IMAGES points the installer at it). It checks
# that Meridian answers on https:// with the pinned certificate, that every
# box's wg0 lists the other two as peers, and that a ping crosses the mesh.
# Prints "install e2e: ok" at the end.
#
# KEEP=1 leaves the boxes running; without it they are removed on success.
# SKIP_BUILD=1 reuses the images from the last run.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
NET=meridian-install
REGISTRY=meridian-install-registry
PORT=5557
TAG=lab
IMAGES="$REGISTRY:5000"
TIMEOUT="${TIMEOUT:-180}"
BOXES=(box-control box-node-1 box-node-2)

fail() { echo "install e2e: FAIL: $*" >&2; exit 1; }
step() { echo "== $*"; }
command -v docker >/dev/null || fail "docker is not installed"
command -v jq >/dev/null || fail "jq is not installed"

in_box() { local b="$1"; shift; docker exec "$b" "$@"; }

cleanup() {
  local rc=$?
  if [ "$rc" -ne 0 ]; then
    for b in "${BOXES[@]}"; do
      echo "--- $b: systemctl --failed; journal tail" >&2
      docker exec "$b" systemctl --no-pager --failed 2>/dev/null >&2 || true
      docker exec "$b" journalctl --no-pager -n 40 -u 'meridian-*' 2>/dev/null >&2 || true
    done
  fi
  if [ "${KEEP:-}" != 1 ] && [ "$rc" -eq 0 ]; then
    docker rm -f -v "${BOXES[@]}" >/dev/null 2>&1 || true
  fi
  exit "$rc"
}
trap cleanup EXIT

step "Network $NET and registry $REGISTRY"
docker network inspect "$NET" >/dev/null 2>&1 || docker network create "$NET" >/dev/null
if ! docker inspect "$REGISTRY" >/dev/null 2>&1; then
  docker run -d --name "$REGISTRY" --network "$NET" -p "127.0.0.1:$PORT:5000" registry:3 >/dev/null
fi

if [ "${SKIP_BUILD:-}" != 1 ]; then
  step "Build and push meridian, meridian-agent, meridian-torii, meridian-kaji"
  build() { # NAME CONTEXT
    docker build -q --build-arg "VERSION=$TAG" -t "127.0.0.1:$PORT/$1:$TAG" "$2" >/dev/null || fail "build $1"
    docker push -q "127.0.0.1:$PORT/$1:$TAG" >/dev/null || fail "push $1"
  }
  build meridian "$ROOT"
  build meridian-agent "$ROOT/agent"
  build meridian-torii "$ROOT/torii"
  build meridian-kaji "$ROOT/kaji"
fi

step "Boxes"
docker build -q -t meridian-install-box:debian12 --build-arg BASE=debian:12 "$ROOT/lab/install" >/dev/null
docker build -q -t meridian-install-box:ubuntu2404 --build-arg BASE=ubuntu:24.04 "$ROOT/lab/install" >/dev/null
box() { # NAME IMAGE
  docker rm -f -v "$1" >/dev/null 2>&1 || true
  docker run -d --name "$1" --hostname "$1" --network "$NET" --privileged --cgroupns=private \
    --tmpfs /run --tmpfs /run/lock -v /var/lib/docker "$2" >/dev/null
}
box box-control meridian-install-box:debian12
box box-node-1 meridian-install-box:ubuntu2404
box box-node-2 meridian-install-box:debian12
gateway="$(docker network inspect -f '{{(index .IPAM.Config 0).Gateway}}' "$NET")"
[ -n "$gateway" ] || fail "$NET has no gateway"
for b in "${BOXES[@]}"; do
  deadline=$((SECONDS + 60))
  until in_box "$b" systemctl is-system-running 2>/dev/null | grep -qE 'running|degraded'; do
    [ $SECONDS -lt $deadline ] || fail "$b: systemd did not come up"
    sleep 1
  done
  docker cp "$ROOT/install.sh" "$b:/root/install.sh"
  # A box's resolver is Docker's 127.0.0.11, which its own containers can't
  # use, and Docker's fallback to 8.8.8.8 may be blocked: they resolve
  # through the lab network's gateway instead, as builds pulling base
  # images need.
  jq --arg dns "$gateway" '.dns = [$dns]' "$ROOT/lab/install/daemon.json" >"/tmp/daemon-$b.json"
  docker cp "/tmp/daemon-$b.json" "$b:/etc/docker/daemon.json"
done
ip_of() { docker inspect -f "{{(index .NetworkSettings.Networks \"$NET\").IPAddress}}" "$1"; }
control_ip="$(ip_of box-control)"

install() { # BOX ARGS...
  local b="$1"; shift
  in_box "$b" env MERIDIAN_IMAGES="$IMAGES" sh /root/install.sh --version "$TAG" "$@" >"/tmp/install-$b.log" 2>&1 ||
    { tail -40 "/tmp/install-$b.log" >&2; fail "install.sh on $b"; }
}

step "Install box-control: control,builder"
install box-control --role control,builder
grep -q "https://$control_ip" "/tmp/install-box-control.log" || fail "the control install didn't print https://$control_ip"
pin="$(sed -n 's/^.*\(sha256\/\/[A-Za-z0-9+\/=]*\).*$/\1/p' /tmp/install-box-control.log | head -1)"
[ -n "$pin" ] || fail "the control install printed no pin"
echo "   Meridian at https://$control_ip, pin $pin"

for b in box-node-1 box-node-2; do
  step "Install $b: node"
  token="$(in_box box-control docker exec meridian meridian join-token --roles node)" || fail "join-token"
  install "$b" --role node --join "https://$control_ip" --token "$token" --pin "$pin"
done

step "Meridian answers on https with the pinned certificate"
in_box box-node-1 curl -fsS -o /dev/null -k --pinnedpubkey "$pin" "https://$control_ip/up" ||
  fail "https://$control_ip/up with the pin"
if in_box box-node-1 curl -fsS -o /dev/null -k --pinnedpubkey "sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" "https://$control_ip/up" 2>/dev/null; then
  fail "a wrong pin was accepted"
fi

step "Every box has the other two as WireGuard peers"
deadline=$((SECONDS + TIMEOUT))
for b in "${BOXES[@]}"; do
  until [ "$(in_box "$b" wg show wg0 peers 2>/dev/null | wc -l | tr -d ' ')" = 2 ]; do
    [ $SECONDS -lt $deadline ] || fail "$b: wg show wg0 peers: $(in_box "$b" wg show wg0 peers 2>&1 | tr '\n' ' ')"
    sleep 2
  done
  echo "   $b: 2 peers"
done

step "A ping crosses the mesh"
for addr in 10.210.0.1 10.210.0.3; do
  deadline=$((SECONDS + 30))
  until in_box box-node-1 ping -c1 -W2 "$addr" >/dev/null 2>&1; do
    [ $SECONDS -lt $deadline ] || fail "box-node-1 can't ping $addr"
    sleep 1
  done
  echo "   box-node-1 → $addr"
done

step "Re-running the control install keeps its identity"
before="$(in_box box-control grep -E '^(SECRET_KEY_BASE|MERIDIAN_SERVER_ID|MERIDIAN_PIN)=' /etc/meridian/meridian.env | sort)"
install box-control --role control,builder
after="$(in_box box-control grep -E '^(SECRET_KEY_BASE|MERIDIAN_SERVER_ID|MERIDIAN_PIN)=' /etc/meridian/meridian.env | sort)"
[ "$before" = "$after" ] || fail "re-running changed the control's keys or identity"

echo "install e2e: ok"
