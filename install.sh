#!/bin/sh
# Meridian's installer. Run it as root on Ubuntu 22.04/24.04 or Debian 12/13,
# a VM or a Proxmox LXC container.
#
# The first server runs Meridian itself:
#
#   curl -fsSL https://raw.githubusercontent.com/bigint/meridian/main/install.sh | sh -s -- --role control,builder,node
#
# Every other server joins with the line Meridian shows under Servers → Add
# server:
#
#   curl -fsSL …/install.sh | sh -s -- --role node --join https://203.0.113.5 --token meridian_join_… --pin sha256//…
#
# Flags:
#   --role R[,R…]     control, builder and node, in any mix
#   --join URL        Meridian's address (not with --role control)
#   --token T         the one-time join token
#   --pin P           sha256//… of Meridian's certificate, when it is self-signed
#   --version V       the release to run, default latest
#   --public-ip IP    the address other servers reach this one at; default
#                     the address the default route leaves from
#
# Everything runs in Docker under systemd, one unit per container,
# meridian-<what>.service. Settings live in /etc/meridian/meridian.env (0600).
# Running it again with the same flags pulls the images and restarts them; it
# never makes new keys or a new identity.
set -eu

ENV_FILE=/etc/meridian/meridian.env
TLS_DIR=/etc/meridian/tls
KAJI_STATE=/var/lib/kaji-node
REGISTRY_DIR=/var/lib/meridian/registry
BUILDKIT_IMAGE=moby/buildkit:v0.35.1
REGISTRY_IMAGE=registry:3
AGENT_STATE=/var/lib/meridian-agent
IMAGES="${MERIDIAN_IMAGES:-ghcr.io/bigint}"

roles="" join_url="" token="" pin="" version=latest public_ip=""

say() { printf '%s\n' "$*"; }
step() { printf '\n== %s\n' "$*"; }
die() { printf 'meridian install: %s\n' "$*" >&2; exit 1; }

usage() {
  die "usage: install.sh --role control[,builder][,node] | builder[,node] | node [--join URL --token T [--pin P]] [--version V] [--public-ip IP]"
}

while [ $# -gt 0 ]; do
  case "$1" in
    --role) [ $# -ge 2 ] || usage; roles="$2"; shift 2 ;;
    --join) [ $# -ge 2 ] || usage; join_url="${2%/}"; shift 2 ;;
    --token) [ $# -ge 2 ] || usage; token="$2"; shift 2 ;;
    --pin) [ $# -ge 2 ] || usage; pin="$2"; shift 2 ;;
    --version) [ $# -ge 2 ] || usage; version="$2"; shift 2 ;;
    --public-ip) [ $# -ge 2 ] || usage; public_ip="$2"; shift 2 ;;
    -h | --help) usage ;;
    *) die "unknown flag $1" ;;
  esac
done

has_role() {
  case ",$roles," in *",$1,"*) return 0 ;; esac
  return 1
}

[ -n "$roles" ] || usage
for r in $(printf '%s' "$roles" | tr ',' ' '); do
  case "$r" in control | builder | node) ;; *) die "$r isn't a role: use control, builder or node" ;; esac
done
if has_role control; then
  [ -z "$join_url" ] || die "a control server runs Meridian itself; leave out --join"
fi
[ "$(id -u)" = 0 ] || die "run it as root"

MERIDIAN_IMAGE="$IMAGES/meridian:$version"
AGENT_IMAGE="$IMAGES/meridian-agent:$version"
TORII_IMAGE="$IMAGES/meridian-torii:$version"
KAJI_IMAGE="$IMAGES/meridian-kaji:$version"

# --- 1. the system ----------------------------------------------------------

check_system() {
  [ -r /etc/os-release ] || die "can't tell which OS this is: no /etc/os-release"
  # shellcheck disable=SC1091
  . /etc/os-release
  case "${ID:-}:${VERSION_ID:-}" in
    ubuntu:22.04 | ubuntu:24.04 | debian:12 | debian:13) ;;
    *) die "${PRETTY_NAME:-this OS} isn't supported: use Ubuntu 22.04 or 24.04, or Debian 12 or 13" ;;
  esac
  command -v systemctl >/dev/null || die "Meridian needs systemd"
  if command -v systemd-detect-virt >/dev/null && [ "$(systemd-detect-virt -c 2>/dev/null || true)" = lxc ]; then
    ok=yes
    [ -c /dev/net/tun ] || ok=no
    if command -v docker >/dev/null && ! docker run --rm hello-world >/dev/null 2>&1; then ok=no; fi
    if [ "$ok" = no ]; then
      cat >&2 <<'EOF'
meridian install: this LXC container can't run Docker or WireGuard yet.
On the Proxmox host, add these to /etc/pve/lxc/<id>.conf, then restart it:

  features: nesting=1,keyctl=1
  lxc.cgroup2.devices.allow: c 10:200 rwm
  lxc.mount.entry: /dev/net/tun dev/net/tun none bind,create=file
EOF
      exit 1
    fi
  fi
}

packages() {
  missing=""
  for p in curl ca-certificates openssl jq; do
    dpkg -s "$p" >/dev/null 2>&1 || missing="$missing $p"
  done
  if [ -n "$missing" ]; then
    apt-get update -qq
    # shellcheck disable=SC2086
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends $missing >/dev/null
  fi
}

# --- 2. Docker --------------------------------------------------------------

install_docker() {
  if ! command -v docker >/dev/null; then
    # shellcheck disable=SC1091
    . /etc/os-release
    step "Installing Docker"
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends gnupg >/dev/null
    install -m 0755 -d /etc/apt/keyrings
    curl -fsSL "https://download.docker.com/linux/$ID/gpg" -o /etc/apt/keyrings/docker.asc
    chmod a+r /etc/apt/keyrings/docker.asc
    printf 'deb [arch=%s signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/%s %s stable\n' \
      "$(dpkg --print-architecture)" "$ID" "$VERSION_CODENAME" >/etc/apt/sources.list.d/docker.list
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq docker-ce docker-ce-cli containerd.io >/dev/null
  fi
  # The builders' registries listen on the mesh over plain HTTP: the mesh is
  # the encryption.
  mkdir -p /etc/docker
  current='{}'
  [ -s /etc/docker/daemon.json ] && current="$(cat /etc/docker/daemon.json)"
  merged="$(printf '%s' "$current" | jq '.["insecure-registries"] = ((.["insecure-registries"] // []) + ["10.210.0.0/16"] | unique)')" ||
    die "/etc/docker/daemon.json isn't valid JSON"
  if [ "$merged" != "$(printf '%s' "$current" | jq .)" ]; then
    printf '%s\n' "$merged" >/etc/docker/daemon.json
    systemctl restart docker
  fi
  systemctl enable --now docker >/dev/null 2>&1
  i=0
  until docker info >/dev/null 2>&1; do
    i=$((i + 1))
    [ $i -lt 30 ] || die "Docker isn't running"
    sleep 1
  done
}

# --- settings ---------------------------------------------------------------

# setting NAME: its value in the env file, or nothing.
setting() {
  [ -f "$ENV_FILE" ] || return 0
  sed -n "s/^$1=//p" "$ENV_FILE" | tail -1
}

# save NAME VALUE: sets NAME in the env file, keeping the rest.
save() {
  [ "$(setting "$1")" != "$2" ] || return 0
  mkdir -p "$(dirname "$ENV_FILE")"
  touch "$ENV_FILE"
  chmod 0600 "$ENV_FILE"
  tmp="$ENV_FILE.tmp"
  grep -v "^$1=" "$ENV_FILE" >"$tmp" || true
  printf '%s=%s\n' "$1" "$2" >>"$tmp"
  chmod 0600 "$tmp"
  mv "$tmp" "$ENV_FILE"
}

detect_ip() {
  if [ -z "$public_ip" ]; then
    public_ip="$(setting MERIDIAN_PUBLIC_IP)"
  fi
  if [ -z "$public_ip" ]; then
    public_ip="$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -1)"
  fi
  [ -n "$public_ip" ] || die "can't tell this server's address; pass --public-ip"
  save MERIDIAN_PUBLIC_IP "$public_ip"
}

# --- systemd units ----------------------------------------------------------

# unit WHAT NAME [EXTRA_UNIT_LINES] -- DOCKER_RUN_ARGS...: writes and
# (re)starts meridian-WHAT.service, which runs container NAME.
unit() {
  what="$1" name="$2" extra="$3"
  shift 3
  [ "$1" = -- ] && shift
  file="/etc/systemd/system/meridian-$what.service"
  {
    printf '[Unit]\nDescription=Meridian: %s\nAfter=docker.service network-online.target\nRequires=docker.service\n\n' "$name"
    printf '[Service]\nExecStartPre=-/usr/bin/docker rm -f %s\n' "$name"
    printf 'ExecStart=/usr/bin/docker run --rm --name %s' "$name"
    for a in "$@"; do printf ' %s' "$a"; done
    printf '\nExecStop=/usr/bin/docker stop %s\n' "$name"
    [ -z "$extra" ] || printf '%s\n' "$extra"
    printf 'Restart=always\nRestartSec=5\n\n[Install]\nWantedBy=multi-user.target\n'
  } >"$file"
  systemctl daemon-reload
  systemctl enable "meridian-$what.service" >/dev/null 2>&1
  systemctl restart "meridian-$what.service"
}

pull() {
  for image in "$@"; do
    docker pull -q "$image" >/dev/null || die "can't pull $image"
  done
}

# --- 3. control -------------------------------------------------------------

control() {
  step "Meridian"
  detect_ip
  # Servers installed before the rename keep their key, so sessions and the
  # setup code survive the upgrade.
  [ -n "$(setting MERIDIAN_SECRET_KEY)" ] || save MERIDIAN_SECRET_KEY "$(setting SECRET_KEY_BASE)"
  [ -n "$(setting MERIDIAN_SECRET_KEY)" ] || save MERIDIAN_SECRET_KEY "$(openssl rand -hex 64)"
  [ -n "$(setting MERIDIAN_SECRETS_KEY)" ] || save MERIDIAN_SECRETS_KEY "$(openssl rand -base64 32)"
  mkdir -p "$TLS_DIR"
  if [ ! -s "$TLS_DIR/cert.pem" ]; then
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -days 3650 -nodes \
      -subj "/CN=$public_ip" -addext "subjectAltName=IP:$public_ip" \
      -keyout "$TLS_DIR/key.pem" -out "$TLS_DIR/cert.pem" >/dev/null 2>&1
    chmod 0600 "$TLS_DIR/key.pem"
  fi
  pin="sha256//$(openssl x509 -in "$TLS_DIR/cert.pem" -pubkey -noout | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | openssl base64 -A)"
  save MERIDIAN_PIN "$pin"
  [ -n "$(setting MERIDIAN_URL)" ] || save MERIDIAN_URL "https://$public_ip"
  join_url="$(setting MERIDIAN_URL)"

  pull "$MERIDIAN_IMAGE" "$TORII_IMAGE"
  docker network inspect meridian-control >/dev/null 2>&1 || docker network create meridian-control >/dev/null
  unit server meridian "" -- --network meridian-control --env-file "$ENV_FILE" \
    -v meridian_data:/meridian/storage "$MERIDIAN_IMAGE"
  torii_extra=""
  # A control node's apps live on the meridian network too.
  if has_role node; then torii_extra="ExecStartPost=-/bin/sh -c 'sleep 2; docker network connect meridian torii'"; fi
  unit torii torii "$torii_extra" -- --network meridian-control -p 80:80 -p 443:443 \
    --log-opt max-size=10m --log-opt max-file=3 \
    -v torii_state:/var/lib/torii -v torii_run:/run/torii -v "$TLS_DIR:/etc/meridian/tls:ro" \
    "$TORII_IMAGE" run --fallback-cert /etc/meridian/tls/cert.pem --fallback-key /etc/meridian/tls/key.pem

  i=0
  until docker exec torii torii list >/dev/null 2>&1; do
    i=$((i + 1))
    [ $i -lt 60 ] || die "Torii didn't start: journalctl -u meridian-torii"
    sleep 1
  done
  docker exec torii torii deploy meridian --target meridian:80 --host "$public_ip" --wait 120s >/dev/null ||
    die "Torii can't reach Meridian: journalctl -u meridian-server"

  if [ -z "$(setting MERIDIAN_TOKEN)" ]; then
    token="$(docker exec meridian meridian join-token --roles "$roles")" || die "can't make this server's join token"
  fi
}

# --- 4. any role: join ------------------------------------------------------

join() {
  step "Joining $join_url"
  if [ -n "$(setting MERIDIAN_TOKEN)" ] && [ -n "$(setting MERIDIAN_SERVER_ID)" ]; then
    say "Already joined as server $(setting MERIDIAN_SERVER_ID); keeping that identity."
    return
  fi
  [ -n "$join_url" ] && [ -n "$token" ] || die "--join and --token are required to join"
  detect_ip
  pull "$KAJI_IMAGE"
  mkdir -p "$KAJI_STATE"
  chmod 0700 "$KAJI_STATE"
  wg_key="$(docker run --rm -v "$KAJI_STATE:$KAJI_STATE" -e KAJI_MESH_KEY="$KAJI_STATE/wg.key" "$KAJI_IMAGE" mesh-key)" ||
    die "can't make this server's WireGuard key"
  machine_id="$(cat /etc/machine-id)"
  body="$(jq -nc --arg t "$token" --arg h "$(hostname)" --arg m "$machine_id" --arg ip "$public_ip" --arg k "$wg_key" \
    '{token: $t, hostname: $h, machine_id: $m, public_ip: $ip, wg_public_key: $k}')"
  if [ -n "$pin" ]; then
    set -- -k --pinnedpubkey "$pin"
  else
    set --
  fi
  result="$(curl -fsS "$@" -X POST -H 'Content-Type: application/json' --data "$body" "$join_url/agent/join")" ||
    die "Meridian at $join_url refused to join this server; the join line works once, for an hour"
  save MERIDIAN_URL "$join_url"
  [ -z "$pin" ] || save MERIDIAN_PIN "$pin"
  save MERIDIAN_TOKEN "$(printf '%s' "$result" | jq -r .agent_token)"
  save MERIDIAN_SERVER_ID "$(printf '%s' "$result" | jq -r .server_id)"
  save MERIDIAN_MESH_ADDRESS "$(printf '%s' "$result" | jq -r .mesh_address)"
  subnet="$(printf '%s' "$result" | jq -r '.subnet // ""')"
  [ -z "$subnet" ] || save MERIDIAN_SUBNET "$subnet"
  say "Joined as server $(setting MERIDIAN_SERVER_ID), $(printf '%s' "$result" | jq -r .mesh_address) on the mesh."
}

run_on_every_server() {
  step "Agent and kaji node"
  pull "$AGENT_IMAGE" "$KAJI_IMAGE"
  subnet="$(setting MERIDIAN_SUBNET)"
  if [ -n "$subnet" ] && ! docker network inspect meridian >/dev/null 2>&1; then
    docker network create --subnet "$subnet" meridian >/dev/null
  fi
  # The agent runs as a non-root user: it reads Docker through the socket's
  # group.
  docker_gid="$(stat -c %g /var/run/docker.sock)"
  mkdir -p "$AGENT_STATE"
  chown 65532:65532 "$AGENT_STATE"
  unit agent meridian-agent "" -- --env-file "$ENV_FILE" -e MERIDIAN_LOGS=1 --group-add "$docker_gid" \
    -v /var/run/docker.sock:/var/run/docker.sock:ro -v /proc:/host/proc:ro \
    -v /etc/machine-id:/host/etc/machine-id:ro -v /etc/hostname:/host/etc/hostname:ro \
    -v "$AGENT_STATE:$AGENT_STATE" \
    "$AGENT_IMAGE"
  mkdir -p /var/run/wireguard
  unit kaji-node kaji-node "" -- --network host --cap-add NET_ADMIN --device /dev/net/tun \
    --env-file "$ENV_FILE" -e KAJI_MESH_KEY="$KAJI_STATE/wg.key" -e KAJI_TORII_IMAGE="$TORII_IMAGE" \
    -v /var/run/docker.sock:/var/run/docker.sock -v "$KAJI_STATE:$KAJI_STATE" \
    -v /var/run/wireguard:/var/run/wireguard -v /etc/hostname:/host/etc/hostname:ro \
    "$KAJI_IMAGE" node
}

# --- 5. builder -------------------------------------------------------------

builder() {
  step "Builder"
  pull "$BUILDKIT_IMAGE" "$REGISTRY_IMAGE"
  mesh_ip="$(setting MERIDIAN_MESH_ADDRESS)"
  mkdir -p "$REGISTRY_DIR"
  # kaji build runs on the host's network, where the name buildkitd doesn't
  # resolve: buildkitd also listens on TCP, published on loopback only.
  unit buildkitd buildkitd "" -- --privileged -p 127.0.0.1:1234:1234 -v buildkit:/var/lib/buildkit "$BUILDKIT_IMAGE" \
    --addr unix:///run/buildkit/buildkitd.sock --addr tcp://0.0.0.0:1234
  # The registry listens on the mesh address only, once wg0 has it.
  unit registry registry "" -- -p "$mesh_ip:5000:5000" -v "$REGISTRY_DIR:/var/lib/registry" "$REGISTRY_IMAGE"
  unit kaji-build kaji-build "" -- --network host --env-file "$ENV_FILE" -e BUILDKIT_HOST=tcp://127.0.0.1:1234 \
    -v /var/run/docker.sock:/var/run/docker.sock "$KAJI_IMAGE" build
}

# --- the run ----------------------------------------------------------------

check_system
packages
install_docker
if has_role control; then control; fi
join
run_on_every_server
if has_role builder; then builder; fi

step "Done"
if has_role control; then
  code="$(docker exec meridian meridian setup-code 2>/dev/null || true)"
  say "Meridian:   $(setting MERIDIAN_URL)"
  say "Setup code: $code"
  say "Pin:        $(setting MERIDIAN_PIN)"
  say "Fingerprint: $(openssl x509 -in "$TLS_DIR/cert.pem" -noout -fingerprint -sha256 | sed 's/^[^=]*=//')"
  say ""
  say "Your browser will warn about the self-signed certificate. Check that its"
  say "SHA-256 fingerprint matches the one above, then sign in with the setup code."
else
  say "This server joined $(setting MERIDIAN_URL) as $roles."
fi
