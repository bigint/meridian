#!/bin/sh
# Meridian's installer. Run it as root on Ubuntu 22.04/24.04 or Debian 12/13,
# a VM or an LXC container.
#
# The first server runs Meridian itself:
#
#   curl -fsSL https://github.com/bigint/meridian/releases/latest/download/install.sh | sh -s -- --role control,builder,node
#
# Every other server joins with the line Meridian shows under Servers → Add
# server:
#
#   curl -fsSL …/install.sh | MERIDIAN_JOIN_TOKEN=meridian_join_… sh -s -- --role node --join https://meridian.example.com
#
# The servers reach one another over Meridian's own WireGuard mesh,
# meridian0, which every server's installer makes with a key of its own
# (/etc/meridian/mesh.key) and Meridian keeps: each server has an address
# in 10.0.0.0/22, and each node's containers a subnet of their own, a /22
# of 10.0.0.0/8. Keep 10.0.0.0/8 off the servers' own networks: this
# refuses a server whose network holds any of 10.0.0.0/22. A server
# whose own address the internet reaches, or that names one with
# --endpoint, is dialled on UDP 51820: let it in, in its firewall and its
# cloud's. A server behind NAT dials those, and servers behind the same NAT
# dial each other on their LAN addresses; any other two reach each other
# through the first server that has an endpoint, so put one with an
# endpoint in the fleet if any two sit behind different NATs.
#
# Meridian speaks plain HTTP, on the control server's 127.0.0.1:80. A
# control server names, with --url, the HTTPS address in front of it on
# this server (a Cloudflare Tunnel or another proxy). Servers reach
# Meridian there, checking its certificate like any HTTPS client, and so
# does GitHub, with pushes.
#
# Flags:
#   --role R[,R…]     control, builder and node, in any mix, set when the
#                     server joins
#   --url URL         a control server: where people and servers reach
#                     Meridian, required the first time; remembered
#   --endpoint H[:P]  where other servers dial this one, an address or
#                     name and a UDP port (default 51820) forwarded to it;
#                     remembered. Without it, a server dialled at its own
#                     address when that is public, and nowhere behind NAT
#   --join URL        Meridian's address (not with --role control)
#   --version V       the release to run, default DEFAULT_VERSION below;
#                     remembered, so a later run without it stays on V
#
# A joined server keeps its roles. To change them, delete the server in
# Meridian, then run a new join line from Servers → Add server with the
# ones you want: it joins again, as a new server. A node keeps its
# container subnet unless another node took it meanwhile; then its apps
# start again on the new one. One that is no longer a builder
# has its BuildKit, registry and builder removed; the images the registry
# held stay in /var/lib/meridian/registry, and BuildKit's cache in the
# meridian_buildkit volume, until you remove them. A control server's roles
# stay as it was installed with.
#
# Secrets come in the environment, never as flags, so no other user sees
# them in the process list:
#   MERIDIAN_JOIN_TOKEN    the one-time join token, with --join
#
# Meridian's own images come from IMAGES below, the GHCR of the repository
# it was released from.
#
# Everything runs in Docker under systemd, one unit per container,
# meridian-<what>.service. A control server runs Meridian, Postgres for its
# records and ClickHouse for its history. Settings live in
# /etc/meridian/meridian.env (0600); meridian-node and meridian-builder get
# only what they need to reach Meridian, in /etc/meridian/client.env.
#
# Running it again with the same flags pulls the images and restarts only the
# containers whose image or settings changed; it never makes new keys,
# passwords or a new identity. Before a new Meridian image starts, the
# records are dumped to /var/lib/meridian/backups.
#
# Back up the records, and keep a copy of /etc/meridian/meridian.env with
# them: its MERIDIAN_SECRETS_KEY is the only key to the secrets they hold.
#
#   docker exec meridian-postgres pg_dump -U meridian meridian > meridian.sql
set -eu
# Every file the installer writes holds a secret or sits next to one: only
# root reads them, unless a file says otherwise.
umask 077

ETC_DIR=/etc/meridian
ENV_FILE=$ETC_DIR/meridian.env
CLIENT_ENV=$ETC_DIR/client.env
POSTGRES_ENV=$ETC_DIR/postgres.env
CLICKHOUSE_ENV=$ETC_DIR/clickhouse.env
CLICKHOUSE_XML=$ETC_DIR/clickhouse.xml
NODE_STATE=/var/lib/meridian-node
REGISTRY_DIR=/var/lib/meridian/registry
# A push holds this file's lock, shared; the registry's garbage collector
# takes it alone, so it never runs during a push.
REGISTRY_LOCK=/var/lib/meridian/registry.lock
BACKUP_DIR=/var/lib/meridian/backups
# Third-party images, by digest. bin/ci checks that node/Dockerfile's
# buildctl comes from the same BuildKit; bin/dev runs the same Postgres and
# ClickHouse.
BUILDKIT_IMAGE=moby/buildkit:v0.35.1@sha256:baf6138eb8c37644800c7c913fba051e840ebb9ba13eaf92d92ef9a1712d0b4c
REGISTRY_IMAGE=registry:3@sha256:29172d09b5bc18e830ee72cb587f969766f6305b479daacab52575e1bbc27469
POSTGRES_IMAGE=postgres:18@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328
CLICKHOUSE_IMAGE=clickhouse/clickhouse-server:25.8@sha256:0152dd511befe6a2c2ef53e930726179669b08116da78500b37c51c96ff5ee77
# Where Meridian's images come from: a release's own copy names its
# repository's GHCR.
IMAGES=ghcr.io/bigint
# The release this script installs without --version. A release's own copy,
# attached to its GitHub release, names its tag; main's takes the latest
# images.
DEFAULT_VERSION=latest
# A release's own copy also names the digest of each of its images, as its
# release built and signed them, and installs that release by digest, so
# nothing pushed to the tag since replaces them. Main's names none.
MERIDIAN_DIGEST=
PROXY_DIGEST=
NODE_DIGEST=
BUILDER_DIGEST=
# The user meridian-proxy and meridian-builder run as, distroless's nonroot,
# and its group: neither runs as root. They read the files of the
# installer's they need through that group.
UNPRIVILEGED=65532
# Where a builder's registry is served, on its mesh address, as
# meridian_proto::node::REGISTRY_PORT has it; the builder pushes to it on
# its loopback.
REGISTRY_PORT=5000
# The units' network's MTU, as meridian-node makes it: under meridian0's,
# so a container's packet for another node crosses the mesh whole.
NETWORK_MTU=1280
# The mesh, as meridian_proto::node::mesh has it.
MESH_INTERFACE=meridian0
MESH_KEY=$ETC_DIR/mesh.key
MESH_PORT=51820
MESH_RANGE=10.0.0.0/22
MESH_PREFIX=22
MESH_ROUTE=10.0.0.0/8
MESH_MTU=1420
# BuildKit's socket, in the volume buildkitd and meridian-builder share.
BUILDKIT_HOST=unix:///run/buildkit/buildkitd.sock

roles="" join_url="" url="" version="" endpoint="" lan="" mesh_key=""
token="${MERIDIAN_JOIN_TOKEN:-}"
# Read once: no command the installer runs needs it in its environment.
unset MERIDIAN_JOIN_TOKEN
in_lxc=no backup="" rejoin=no

say() { printf '%s\n' "$*"; }
step() { printf '\n== %s\n' "$*"; }
die() { printf 'meridian install: %s\n' "$*" >&2; exit 1; }

usage() {
  die "usage: install.sh --role control[,builder][,node] | builder[,node] | node [--url URL | --join URL] [--endpoint HOST[:PORT]] [--version V], with MERIDIAN_JOIN_TOKEN to join"
}

has_role() {
  case ",$roles," in *",$1,"*) return 0 ;; esac
  return 1
}

# apt_get ARGS...: apt-get, quiet, waiting for another apt (cloud-init,
# unattended-upgrades) to let go of its lock.
apt_get() {
  DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 -qq "$@"
}

# --- 1. the system ----------------------------------------------------------

lxc_unfit() {
  cat >&2 <<'EOF'
meridian install: this LXC container can't run Docker yet. On its host,
let it nest containers and use keyctl, then restart it.
EOF
  exit 1
}

check_system() {
  [ -r /etc/os-release ] || die "can't tell which OS this is: no /etc/os-release"
  # shellcheck disable=SC1091
  . /etc/os-release
  case "${ID:-}:${VERSION_ID:-}" in
    ubuntu:22.04 | ubuntu:24.04 | debian:12 | debian:13) ;;
    *) die "${PRETTY_NAME:-this OS} isn't supported: use Ubuntu 22.04 or 24.04, or Debian 12 or 13" ;;
  esac
  command -v systemctl >/dev/null || die "Meridian needs systemd"
  # Whether Docker runs here is known once it's installed: see
  # check_lxc_docker.
  if command -v systemd-detect-virt >/dev/null && [ "$(systemd-detect-virt -c 2>/dev/null || true)" = lxc ]; then
    in_lxc=yes
  fi
}

packages() {
  missing=""
  command -v curl >/dev/null || missing="$missing curl"
  command -v openssl >/dev/null || missing="$missing openssl"
  command -v jq >/dev/null || missing="$missing jq"
  command -v ss >/dev/null && command -v ip >/dev/null || missing="$missing iproute2"
  command -v wg >/dev/null || missing="$missing wireguard-tools"
  [ -s /etc/ssl/certs/ca-certificates.crt ] || missing="$missing ca-certificates"
  if [ -n "$missing" ]; then
    apt_get update
    # shellcheck disable=SC2086
    apt_get install -y --no-install-recommends $missing >/dev/null
  fi
}

# --- 2. Docker --------------------------------------------------------------

docker_failed() {
  [ "$in_lxc" = no ] || lxc_unfit
  die "Docker won't start: journalctl -u docker"
}

install_docker() {
  if command -v snap >/dev/null && snap list docker >/dev/null 2>&1; then
    die "Docker from snap isn't supported: snap remove docker, then run this again"
  fi
  if command -v docker >/dev/null; then
    if docker --version 2>/dev/null | grep -qi podman; then
      die "docker here is Podman, which isn't supported: install Docker Engine"
    fi
  else
    # shellcheck disable=SC1091
    . /etc/os-release
    step "Installing Docker"
    install -m 0755 -d /etc/apt/keyrings
    curl -fsSL "https://download.docker.com/linux/$ID/gpg" -o /etc/apt/keyrings/docker.asc
    chmod a+r /etc/apt/keyrings/docker.asc
    printf 'deb [arch=%s signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/%s %s stable\n' \
      "$(dpkg --print-architecture)" "$ID" "$VERSION_CODENAME" >/etc/apt/sources.list.d/docker.list
    chmod 0644 /etc/apt/sources.list.d/docker.list
    apt_get update
    apt_get install -y docker-ce docker-ce-cli containerd.io >/dev/null
  fi
  systemctl enable --now docker >/dev/null 2>&1 || docker_failed
  i=0
  until docker info >/dev/null 2>&1; do
    i=$((i + 1))
    [ $i -lt 30 ] || docker_failed
    sleep 1
  done
  DOCKER="$(command -v docker)"
}

# In an LXC container, Docker may install and still not run a container.
check_lxc_docker() {
  [ "$in_lxc" = yes ] || return 0
  pull "$NODE_IMAGE"
  docker run --rm "$NODE_IMAGE" version >/dev/null 2>&1 || lxc_unfit
}

# Ports a first install needs, before anything takes them. Only Meridian
# publishes 80, on a control server: a node's proxy publishes none, as
# Cloudflare reaches it through the tunnel.
check_ports() {
  if has_role control && [ -z "$(docker ps -aq --filter 'name=^meridian$')" ]; then
    in_use="$(ss -Hltnp "sport = :80")"
    [ -z "$in_use" ] || die "port 80 is taken, and Meridian serves it: $in_use"
  fi
}

# --- settings ---------------------------------------------------------------

# setting NAME [FILE]: its value in the env file (or FILE), or nothing.
setting() {
  file="${2:-$ENV_FILE}"
  [ -f "$file" ] || return 0
  sed -n "s/^$1=//p" "$file" | tail -1
}

# save NAME VALUE [FILE]: sets NAME in the env file (or FILE), keeping the
# rest.
save() {
  file="${3:-$ENV_FILE}"
  [ "$(setting "$1" "$file")" != "$2" ] || return 0
  mkdir -p "$(dirname "$file")"
  touch "$file"
  chmod 0600 "$file"
  # A new file, so it gets the umask's mode, never a leftover's.
  tmp="$file.tmp"
  rm -f "$tmp"
  grep -v "^$1=" "$file" >"$tmp" || true
  printf '%s=%s\n' "$1" "$2" >>"$tmp"
  mv "$tmp" "$file"
}

# forget NAME [FILE]: takes NAME out of the env file (or FILE), keeping the
# rest.
forget() {
  file="${2:-$ENV_FILE}"
  grep -q "^$1=" "$file" 2>/dev/null || return 0
  tmp="$file.tmp"
  rm -f "$tmp"
  grep -v "^$1=" "$file" >"$tmp" || true
  mv "$tmp" "$file"
}

# password NAME [FILE]: NAME's value, made and saved the first time.
password() {
  [ -n "$(setting "$1" "${2:-}")" ] || save "$1" "$(openssl rand -hex 24)" "${2:-}"
  setting "$1" "${2:-}"
}

# public ADDRESS: whether ADDRESS, an IPv4 address, is one the internet
# reaches: none of the private, CGNAT, loopback or link-local ranges.
public() {
  case "$1" in
    '' | 10.* | 127.* | 169.254.* | 192.168.* | 0.*) return 1 ;;
    172.1[6-9].* | 172.2[0-9].* | 172.3[01].*) return 1 ;;
    100.6[4-9].* | 100.[7-9][0-9].* | 100.1[01][0-9].* | 100.12[0-7].*) return 1 ;;
  esac
  return 0
}

# ipv4_number ADDRESS: ADDRESS, dotted, as one number.
ipv4_number() {
  n_a=${1%%.*} n_rest=${1#*.}
  n_b=${n_rest%%.*} n_rest=${n_rest#*.}
  n_c=${n_rest%%.*} n_d=${n_rest#*.}
  echo $(((n_a << 24) + (n_b << 16) + (n_c << 8) + n_d))
}

# mesh_room: dies when a route of this server's own network holds any of
# MESH_RANGE, the servers' mesh addresses. A home router's 10.0.0.0/24, or
# a cloud's default 10.0.0.0/24 subnet, would take them off meridian0, and
# could give a server the router's own address.
mesh_room() {
  mr_start=$(ipv4_number "${MESH_RANGE%/*}")
  mr_end=$((mr_start + (1 << (32 - MESH_PREFIX)) - 1))
  mr_routes="$(ip -4 -o route show table main | awk -v mesh="$MESH_INTERFACE" '
    { prefix = $1; dev = "-" }
    prefix ~ /^(blackhole|unreachable|prohibit|throw)$/ { dev = prefix; prefix = $2 }
    prefix == "default" { next }
    { for (i = 1; i < NF; i++) if ($i == "dev") dev = $(i + 1) }
    dev == mesh { next }
    { print prefix "@" dev }')"
  for mr_route in $mr_routes; do
    mr_dev=${mr_route#*@} mr_net=${mr_route%@*}
    case "$mr_net" in */*) mr_bits=${mr_net#*/} mr_net=${mr_net%/*} ;; *) mr_bits=32 ;; esac
    case "$mr_net" in *.*.*.*) ;; *) continue ;; esac
    case "$mr_net$mr_bits" in *[!0-9.]*) continue ;; esac
    mr_size=$((1 << (32 - mr_bits)))
    mr_low=$(($(ipv4_number "$mr_net") & ~(mr_size - 1) & 0xffffffff))
    [ "$mr_low" -le "$mr_end" ] && [ $((mr_low + mr_size - 1)) -ge "$mr_start" ] || continue
    die "this server's network $mr_net/$mr_bits, on $mr_dev, overlaps $MESH_RANGE, the addresses Meridian's mesh gives its servers: move that network off $MESH_RANGE (in the router's or the cloud network's settings), then run this again"
  done
}

# mesh_identity: this server's WireGuard key, made once and kept in
# MESH_KEY, whose public half is mesh_key; endpoint, where other servers
# dial it: --endpoint, else its own address when the internet reaches it,
# else none, behind NAT, where it dials them; and lan, its private
# address, which a server behind the same NAT dials.
mesh_identity() {
  mesh_room
  if [ ! -s "$MESH_KEY" ]; then
    rm -f "$MESH_KEY.tmp"
    wg genkey >"$MESH_KEY.tmp" || die "can't make this server's WireGuard key: wg genkey"
    mv "$MESH_KEY.tmp" "$MESH_KEY"
  fi
  chmod 0600 "$MESH_KEY"
  mesh_key="$(wg pubkey <"$MESH_KEY")" || die "$MESH_KEY isn't a WireGuard key: move it away, then run this again"
  if [ -n "$endpoint" ]; then
    case "$endpoint" in *:*) ;; *) endpoint="$endpoint:$MESH_PORT" ;; esac
    save MERIDIAN_ENDPOINT "$endpoint"
  fi
  endpoint="$(setting MERIDIAN_ENDPOINT)"
  # The address its traffic to the internet leaves from: asking sends
  # nothing.
  source_address="$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -1)"
  if public "$source_address"; then
    [ -n "$endpoint" ] || endpoint="$source_address:$MESH_PORT"
  else
    case "$source_address" in 10.*) ;; *) lan="$source_address" ;; esac
  fi
}

# mesh_up: meridian-mesh.service, which makes meridian0 at boot with this
# server's key and its mesh address, MERIDIAN_MESH_ADDRESS, before Docker
# and meridian-node: the registry is published on it, and meridian-node
# sets its peers, as Meridian says, and keeps them while Meridian is out of
# reach. A restart keeps the peers it has.
mesh_up() {
  address="$(setting MERIDIAN_MESH_ADDRESS)"
  [ -n "$address" ] || die "Meridian gave this server no mesh address: run this again"
  ip_command="$(command -v ip)" wg_command="$(command -v wg)"
  file=/etc/systemd/system/meridian-mesh.service
  text="$(
    printf '[Unit]\nDescription=Meridian: the mesh, %s\n' "$MESH_INTERFACE"
    printf 'Wants=network-online.target\nAfter=network-online.target\nBefore=docker.service\n'
    printf '\n[Service]\nType=oneshot\nRemainAfterExit=yes\n'
    printf 'ExecStartPre=-%s link add %s type wireguard\n' "$ip_command" "$MESH_INTERFACE"
    printf 'ExecStart=%s set %s listen-port %s private-key %s\n' "$wg_command" "$MESH_INTERFACE" "$MESH_PORT" "$MESH_KEY"
    printf 'ExecStart=%s address replace %s/%s dev %s\n' "$ip_command" "$address" "$MESH_PREFIX" "$MESH_INTERFACE"
    printf 'ExecStart=%s link set %s mtu %s up\n' "$ip_command" "$MESH_INTERFACE" "$MESH_MTU"
    printf 'ExecStart=%s -4 route replace %s dev %s\n' "$ip_command" "$MESH_ROUTE" "$MESH_INTERFACE"
    # Ahead of the rules a VPN on this server adds: no route another table
    # holds for part of 10.0.0.0/8 takes the mesh's traffic.
    printf 'ExecStart=-%s -4 rule del pref 5200\n' "$ip_command"
    printf 'ExecStart=%s -4 rule add pref 5200 to %s lookup main\n' "$ip_command" "$MESH_ROUTE"
    printf '\n[Install]\nWantedBy=multi-user.target\n'
  )"
  if [ "$(cat "$file" 2>/dev/null || true)" != "$text" ]; then
    printf '%s\n' "$text" >"$file"
    chmod 0644 "$file"
    systemctl daemon-reload
    systemctl enable meridian-mesh.service >/dev/null 2>&1 || die "can't enable meridian-mesh.service: systemctl status meridian-mesh.service"
    systemctl restart meridian-mesh.service || mesh_failed
  else
    systemctl start meridian-mesh.service || mesh_failed
  fi
  # An address it had before joining again goes.
  for old in $(ip -4 -o address show dev "$MESH_INTERFACE" | awk '{ print $4 }'); do
    [ "$old" = "$address/$MESH_PREFIX" ] || ip address del "$old" dev "$MESH_INTERFACE"
  done
  say "This server is $address on the mesh${endpoint:+, dialled at $endpoint}."
}

mesh_failed() {
  if [ "$in_lxc" = yes ]; then
    die "this LXC container can't make a WireGuard interface: its host's kernel needs WireGuard (Linux 5.6 or later), and the container NET_ADMIN. journalctl -u meridian-mesh"
  fi
  die "can't make $MESH_INTERFACE, Meridian's WireGuard interface: journalctl -u meridian-mesh"
}

# trust_registries: Docker pulls from the builders' registries over plain
# HTTP, on their mesh addresses: WireGuard encrypts the way, and only the
# servers reach them, never a container. Docker takes the setting again on
# a reload, which restarts no container.
trust_registries() {
  daemon=/etc/docker/daemon.json
  config="$(cat "$daemon" 2>/dev/null || true)"
  [ -n "$config" ] || config='{}'
  printf '%s' "$config" | jq -e --arg r "$MESH_RANGE" '(."insecure-registries" // []) | index($r)' >/dev/null 2>&1 && return 0
  config="$(printf '%s' "$config" | jq --arg r "$MESH_RANGE" '."insecure-registries" = ((."insecure-registries" // []) + [$r])')" ||
    die "$daemon isn't JSON: fix it, then run this again"
  rm -f "$daemon.tmp"
  printf '%s\n' "$config" >"$daemon.tmp"
  chmod 0644 "$daemon.tmp"
  mv "$daemon.tmp" "$daemon"
  systemctl reload docker || die "Docker won't take $daemon: journalctl -u docker"
}

# What meridian-node and meridian-builder need to reach Meridian, and
# nothing else: never the control plane's keys or database passwords.
write_client_env() {
  rm -f "$CLIENT_ENV.tmp"
  {
    printf 'MERIDIAN_URL=%s\n' "$(setting MERIDIAN_URL)"
    printf 'MERIDIAN_TOKEN=%s\n' "$(setting MERIDIAN_TOKEN)"
  } >"$CLIENT_ENV.tmp"
  mv "$CLIENT_ENV.tmp" "$CLIENT_ENV"
}

# --- systemd units ----------------------------------------------------------

# dns_ready: a command that waits, a minute at most, until this server
# resolves Meridian's host. A container copies the host's /etc/resolv.conf
# as it starts, and at boot meridian-node and meridian-builder can start
# before the network's resolver is set: they would ask none until they
# next restart. It gives up after a minute, so a server whose network
# won't come up still starts, and a node serves what it saved. Nothing to wait for with no host, or an IPv6
# address.
dns_ready() {
  dns_host="$(setting MERIDIAN_URL | sed -e 's|^[a-zA-Z]*://||' -e 's|[/:].*||')"
  case "$dns_host" in '' | '['*) return ;; esac
  printf '%s 60 /bin/sh -c "until getent hosts %s >/dev/null; do sleep 1; done"' "$(command -v timeout)" "$dns_host"
}

# current NAME: whether container NAME runs the newest pulled copy of its
# image.
current() {
  [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = true ] || return 1
  image="$(docker inspect -f '{{.Config.Image}}' "$1")"
  [ "$(docker inspect -f '{{.Image}}' "$1")" = "$(docker image inspect -f '{{.Id}}' "$image" 2>/dev/null)" ]
}

# unit WHAT NAME [OPTION]... -- DOCKER_RUN_ARGS...: writes
# meridian-WHAT.service, which runs container NAME, and starts it. It is
# restarted only when its unit, its image or a file it reads at start
# changed. Options:
#   --after U    start after unit U
#   --wants U    start U too, and after it
#   --pre CMD    an ExecStartPre line, run before the container starts, whose
#                failure doesn't stop it; none when CMD is empty
#   --stop S     seconds docker stop gives it to finish, default 15
# The files its --env-file arguments name count as files it reads at start.
unit() {
  what="$1" name="$2"
  shift 2
  after="" wants="" pre="" stop=15 watch=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --after) after="$after $2"; shift 2 ;;
      --pre) pre="$2"; shift 2 ;;
      --wants) wants="$wants $2"; after="$after $2"; shift 2 ;;
      --stop) stop="$2"; shift 2 ;;
      --) shift; break ;;
      *) die "unit $what: unknown option $1" ;;
    esac
  done
  previous=""
  for a in "$@"; do
    [ "$previous" != --env-file ] || watch="$watch $a"
    if [ "$previous" = -v ]; then
      case "$a" in "$ETC_DIR"/*) watch="$watch ${a%%:*}" ;; esac
    fi
    previous="$a"
  done
  service="meridian-$what.service"
  file="/etc/systemd/system/$service"
  text="$(
    printf '[Unit]\nDescription=Meridian: %s\n' "$name"
    printf 'Wants=network-online.target%s\n' "$wants"
    printf 'After=docker.service network-online.target%s\nRequires=docker.service\n' "$after"
    if [ -n "$watch" ]; then
      # shellcheck disable=SC2086 # a list of paths
      printf '# Files it reads at start, by digest: %s\n' "$(cat $watch | sha256sum | cut -d' ' -f1)"
    fi
    printf '\n[Service]\nExecStartPre=-%s rm -f %s\n' "$DOCKER" "$name"
    [ -z "$pre" ] || printf 'ExecStartPre=-%s\n' "$pre"
    printf 'ExecStart=%s run --rm --name %s --log-opt max-size=10m --log-opt max-file=3' "$DOCKER" "$name"
    for a in "$@"; do printf ' %s' "$a"; done
    printf '\n'
    printf 'ExecStop=%s stop -t %s %s\nTimeoutStopSec=%s\n' "$DOCKER" "$stop" "$name" "$((stop + 15))"
    # Meridian's binaries exit 78 (EX_CONFIG) on a setting a restart can't
    # fix: the unit stops there.
    printf 'Restart=always\nRestartSec=5\nRestartPreventExitStatus=78\n\n[Install]\nWantedBy=multi-user.target docker.service\n'
  )"
  if [ "$(cat "$file" 2>/dev/null || true)" != "$text" ]; then
    # Stopped as it was defined, so a container it named before stops too.
    [ ! -f "$file" ] || systemctl stop "$service" 2>/dev/null || true
    printf '%s\n' "$text" >"$file"
    chmod 0644 "$file"
    systemctl daemon-reload
    systemctl enable "$service" >/dev/null 2>&1 || die "can't enable $service: systemctl status $service"
    systemctl restart "$service"
  elif ! current "$name"; then
    systemctl enable "$service" >/dev/null 2>&1 || die "can't enable $service: systemctl status $service"
    systemctl restart "$service"
  fi
}

pull() {
  for image in "$@"; do
    docker pull -q "$image" >/dev/null || die "can't pull $image"
  done
}

# image NAME DIGEST: Meridian's image NAME of the release being installed;
# by DIGEST too when that is the release this copy names.
image() {
  if [ -n "$2" ] && [ "$version" = "$DEFAULT_VERSION" ]; then
    printf '%s/%s:%s@%s\n' "$IMAGES" "$1" "$version" "$2"
  else
    printf '%s/%s:%s\n' "$IMAGES" "$1" "$version"
  fi
}

# proxy_volumes: makes the proxy's volumes, for its routes and its control
# socket, and hands them to the user it runs as.
proxy_volumes() {
  for volume in meridian_proxy_state meridian_proxy_run; do
    docker volume create "$volume" >/dev/null
    chown "$UNPRIVILEGED:$UNPRIVILEGED" "$(docker volume inspect -f '{{.Mountpoint}}' "$volume")"
  done
}

# --- 3. control -------------------------------------------------------------

# The Postgres Meridian keeps its records in, which this server runs.
run_postgres() {
  step "Postgres"
  pull "$POSTGRES_IMAGE"
  if docker volume inspect meridian_postgres >/dev/null 2>&1; then
    [ -n "$(setting POSTGRES_PASSWORD "$POSTGRES_ENV")" ] ||
      die "the meridian_postgres volume holds the records, but its password in $POSTGRES_ENV is gone: restore that file, then run this again"
    # The image keeps a cluster in a directory named for its major version:
    # another major's data would be left behind for an empty cluster.
    major="$(docker image inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$POSTGRES_IMAGE" | sed -n 's/^PG_MAJOR=//p')"
    clusters="$(docker run --rm --entrypoint ls -v meridian_postgres:/v:ro "$POSTGRES_IMAGE" /v | grep -E '^[0-9]+$' || true)"
    if [ -n "$clusters" ] && ! printf '%s\n' "$clusters" | grep -qx "$major"; then
      die "the records in meridian_postgres are Postgres $(printf '%s' "$clusters" | paste -sd, -) data, and this installer runs Postgres $major: move them to $major with pg_upgrade first"
    fi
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

# The ClickHouse Meridian keeps its history in, named in Meridian's
# environment (MERIDIAN_CLICKHOUSE_*) and connected on every start.
run_clickhouse() {
  step "ClickHouse"
  pull "$CLICKHOUSE_IMAGE"
  save CLICKHOUSE_USER meridian "$CLICKHOUSE_ENV"
  save CLICKHOUSE_DB meridian "$CLICKHOUSE_ENV"
  save MERIDIAN_CLICKHOUSE_URL http://meridian-clickhouse:8123
  save MERIDIAN_CLICKHOUSE_USER meridian
  save MERIDIAN_CLICKHOUSE_PASSWORD "$(password CLICKHOUSE_PASSWORD "$CLICKHOUSE_ENV")"
  save MERIDIAN_CLICKHOUSE_DB meridian
  # Its own logs at warning, and none of its trace or profile tables:
  # at trace it logs every insert and merge, into tables that it merges too.
  printf '%s\n' '<clickhouse>' '  <logger><level>warning</level></logger>' \
    '  <text_log remove="1"/>' '  <trace_log remove="1"/>' '  <processors_profile_log remove="1"/>' \
    '</clickhouse>' >"$CLICKHOUSE_XML"
  chmod 0644 "$CLICKHOUSE_XML"
  # A quarter of the machine's memory. ClickHouse sizes itself from its
  # container's limit; without one it takes the whole host's memory as its
  # own, which in a container is more than the machine has.
  memory="$(awk '/^MemTotal:/ { print int($2 / 4) "k" }' /proc/meminfo)"
  unit clickhouse meridian-clickhouse --stop 60 -- --network meridian-control --env-file "$CLICKHOUSE_ENV" \
    --memory "$memory" --ulimit nofile=262144:262144 -v meridian_clickhouse:/var/lib/clickhouse \
    -v "$CLICKHOUSE_XML:/etc/clickhouse-server/config.d/meridian.xml:ro" "$CLICKHOUSE_IMAGE"
  # /ping needs no password, so none shows in the host's process list.
  i=0
  until docker exec meridian-clickhouse wget -qO- http://127.0.0.1:8123/ping >/dev/null 2>&1; do
    i=$((i + 1))
    [ $i -lt 90 ] || die "ClickHouse didn't start: journalctl -u meridian-clickhouse"
    sleep 1
  done
}

# Dumps the records before a new Meridian image migrates them,
# keeping the newest five dumps.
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
  case "$(setting MERIDIAN_URL)" in
    "") die "--url is required: the HTTPS address people, the servers and GitHub reach Meridian at, in front of 127.0.0.1:80 on this server (a Cloudflare Tunnel or another proxy)" ;;
  esac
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
  # 80 is published on 127.0.0.1 alone, for HTTPS in front on this server.
  unit server meridian --wants meridian-postgres.service --wants meridian-clickhouse.service --stop 30 -- --network meridian-control -p 127.0.0.1:80:80 \
    --env-file "$ENV_FILE" "$MERIDIAN_IMAGE"
  i=0
  until curl -s -o /dev/null --max-time 2 http://127.0.0.1/; do
    i=$((i + 1))
    [ $i -lt 120 ] || die "Meridian didn't start: journalctl -u meridian-server${backup:+. The records from before the upgrade are in $backup}"
    sleep 1
  done
  if [ -z "$(setting MERIDIAN_TOKEN)" ]; then
    token="$(docker exec meridian meridian join-token --roles "$roles")" || die "can't make this server's join token"
  fi
}

# --- 4. any role: join ------------------------------------------------------

# joined: whether this server has an identity of its own from joining.
joined() {
  [ -n "$(setting MERIDIAN_TOKEN)" ] && [ -n "$(setting MERIDIAN_SERVER_ID)" ]
}

# revoked: whether Meridian turns this server's saved identity away, as it
# does once the server is deleted there. Anything but a 401 (no answer
# included) keeps the identity. The token reaches curl on stdin, never in
# its arguments.
revoked() {
  status="$(printf 'header = "Authorization: Bearer %s"\n' "$(setting MERIDIAN_TOKEN)" |
    curl -sS -o /dev/null -w '%{http_code}' --max-time 15 -K - "${join_url:-$(setting MERIDIAN_URL)}/agent/node" 2>/dev/null || true)"
  [ "$status" = 401 ]
}

# identity: whether this server keeps the identity it joined with, as every
# run does but a new join line on a server Meridian deleted, which joins it
# again (rejoin=yes). A kept identity keeps the roles Meridian holds from
# when it joined; joining again takes the roles as given. So a server that
# joined with the wrong ones is deleted in Meridian and joined again to fix
# them.
identity() {
  if joined && [ -n "$token" ] && revoked; then
    rejoin=yes
  fi
  if [ "$rejoin" = no ]; then
    joined_as="$(setting MERIDIAN_ROLES)"
    # Join lines name builder and node alone: a control server's roles stay.
    case ",$joined_as,$role_set," in
      *,control,*) again="" ;;
      *) again=", or delete the server in Meridian and run a new join line from Servers → Add server with the ones you want" ;;
    esac
    if [ -n "$joined_as" ] && [ "$joined_as" != "$role_set" ]; then
      die "this server joined as $joined_as, and roles are set when a server joins: run this again with --role $joined_as$again"
    fi
  fi
}

# enter_mesh: tells Meridian this server's mesh key and endpoints, and
# saves the mesh address and container subnet Meridian has for it now over
# the ones it joined with, since a release may number the subnets anew;
# replace_network then moves the units' network to it. Kept while Meridian
# doesn't answer, once known. The token reaches curl on stdin, never in its
# arguments.
enter_mesh() {
  answer="$(printf 'header = "Authorization: Bearer %s"\n' "$(setting MERIDIAN_TOKEN)" |
    curl -sS --fail --max-time 15 -K - -X PUT -H 'Content-Type: application/json' \
      --data-raw "$(mesh_body)" "$(setting MERIDIAN_URL)/agent/node" 2>/dev/null)" || answer=""
  if [ -z "$answer" ]; then
    [ -n "$(setting MERIDIAN_MESH_ADDRESS)" ] ||
      die "Meridian at $(setting MERIDIAN_URL) didn't answer, and this server has no mesh address yet: run this again once it does"
    say "Meridian didn't answer: keeping this server's mesh address and subnet."
    return 0
  fi
  address="$(printf '%s' "$answer" | jq -r '.address // ""')"
  [ -n "$address" ] || die "Meridian gave this server no mesh address"
  save MERIDIAN_MESH_ADDRESS "$address"
  fresh="$(printf '%s' "$answer" | jq -r '.subnet // ""')"
  if [ -n "$fresh" ]; then save MERIDIAN_SUBNET "$fresh"; else forget MERIDIAN_SUBNET; fi
}

# mesh_body: this server's mesh identity, as Meridian reads it.
mesh_body() {
  jq -nc --arg k "$mesh_key" --arg e "$endpoint" --arg l "$lan" \
    '{key: $k, endpoint: (if $e == "" then null else $e end), lan: (if $l == "" then null else $l end)}'
}

join() {
  step "Joining $join_url"
  if [ "$rejoin" = yes ]; then
    say "Meridian no longer knows server $(setting MERIDIAN_SERVER_ID); joining again."
  elif joined; then
    say "Already joined as server $(setting MERIDIAN_SERVER_ID); keeping that identity."
    save MERIDIAN_ROLES "$role_set"
    enter_mesh
    return
  fi
  [ -n "$join_url" ] && [ -n "$token" ] || die "--join and MERIDIAN_JOIN_TOKEN are required to join"
  pull "$NODE_IMAGE"
  mkdir -p "$NODE_STATE"
  chmod 0700 "$NODE_STATE"
  machine_id="$(cat /etc/machine-id)"
  # The token reaches jq in its environment, never its arguments.
  body="$(MERIDIAN_JOIN_TOKEN="$token" jq -nc --arg h "$(hostname)" --arg m "$machine_id" --argjson mesh "$(mesh_body)" \
    '{token: env.MERIDIAN_JOIN_TOKEN, hostname: $h, machine_id: $m, mesh: $mesh}')"
  # The body, with the token, goes on stdin: never in the process list.
  errors="$(mktemp)"
  if ! result="$(printf '%s' "$body" | curl -sS --fail-with-body -X POST -H 'Content-Type: application/json' --data-binary @- "$join_url/agent/join" 2>"$errors")"; then
    reason="$(printf '%s' "$result" | jq -r '.error // empty' 2>/dev/null || true)"
    [ -n "$reason" ] || reason="$(cat "$errors")"
    rm -f "$errors"
    reason="${reason%.}"
    die "Meridian at $join_url didn't take this server: ${reason:-no answer}. A join line works once, for an hour."
  fi
  rm -f "$errors"
  save MERIDIAN_URL "$join_url"
  save MERIDIAN_TOKEN "$(printf '%s' "$result" | jq -r .agent_token)"
  save MERIDIAN_SERVER_ID "$(printf '%s' "$result" | jq -r .server_id)"
  save MERIDIAN_ROLES "$role_set"
  save MERIDIAN_MESH_ADDRESS "$(printf '%s' "$result" | jq -r .address)"
  # A server joined again may be a node no longer: it has no subnet then.
  subnet="$(printf '%s' "$result" | jq -r '.subnet // ""')"
  if [ -n "$subnet" ]; then save MERIDIAN_SUBNET "$subnet"; else forget MERIDIAN_SUBNET; fi
  say "Joined as server $(setting MERIDIAN_SERVER_ID)${subnet:+, its containers on $subnet}."
}

# replace_network: the units' network on another subnet than this server's,
# MERIDIAN_SUBNET, is one a server joined again kept from before: Meridian
# gives it back its old subnet only while no other node took it, and none to
# a server no longer a node. Docker can't move a network, and meridian-node
# won't use one on the wrong subnet, so the network goes before
# meridian-node starts again, with the units' containers and tunnel
# connectors, which Meridian runs again on the new one, and what
# meridian-node remembered of them. The proxy goes too, with the container
# that holds its network, which meridian-node makes again at the new
# subnet's last host; its routes stay in its volume. The services' volumes
# stay.
replace_network() {
  docker network inspect meridian >/dev/null 2>&1 || return 0
  have="$(docker network inspect -f '{{range .IPAM.Config}}{{println .Subnet}}{{end}}' meridian | grep -m1 '^[0-9]*\.[0-9]*\.[0-9]*\.[0-9]*/[0-9]*$' || true)"
  [ "$have" != "$subnet" ] || return 0
  # With no subnet, meridian-node makes it on Docker's own pool: only a
  # server joined again without the node role gives that one up.
  [ -n "$subnet" ] || [ "$rejoin" = yes ] || return 0
  say "The units' network is on ${have:-no subnet}, and this server's subnet is ${subnet:-none} now: replacing it."
  systemctl stop meridian-node.service 2>/dev/null || true
  {
    docker ps -aq --no-trunc --filter label=meridian.deployment
    docker ps -aq --no-trunc --filter label=meridian.tunnel.hash
    docker ps -aq --no-trunc --filter label=meridian.proxy.hash
    docker ps -aq --no-trunc --filter network=meridian
  } | sort -u | xargs -r docker rm -f >/dev/null
  docker network rm meridian >/dev/null || die "can't remove the meridian network on $have: docker network inspect meridian"
  rm -f "$NODE_STATE/state.json" "$NODE_STATE/state.json.offline"
}

# bridge_filter: has the kernel show iptables what passes between two
# containers on one bridge, now and at every boot. meridian-node keeps one
# project's containers from another's with iptables, and without this,
# two containers on one server reach each other past those rules. Docker
# loads br_netfilter only when it needs it itself. An LXC container can't
# load a module: its host has to, and the setting is then its own.
bridge_filter() {
  bf_key=/proc/sys/net/bridge/bridge-nf-call-iptables
  mkdir -p /etc/modules-load.d /etc/sysctl.d
  if modprobe br_netfilter 2>/dev/null; then
    printf 'br_netfilter\n' >/etc/modules-load.d/meridian.conf
  fi
  if [ -e "$bf_key" ]; then
    printf 'net.bridge.bridge-nf-call-iptables = 1\n' >/etc/sysctl.d/90-meridian.conf
    # Refused where the container may not set it: the check below says so.
    echo 1 2>/dev/null >"$bf_key" || true
  fi
  [ "$(cat "$bf_key" 2>/dev/null || true)" = 1 ] && return 0
  say ""
  say "WARNING: this server can't keep one project's containers from another's."
  say "Its kernel doesn't show iptables what passes between containers on one"
  say "bridge. Projects stay apart between servers, but not on this one."
  if [ "$in_lxc" = yes ]; then
    say "On this LXC container's host, run: modprobe br_netfilter"
    say "and add br_netfilter to its /etc/modules-load.d, then run this again."
  else
    say "Load the br_netfilter module and set net.bridge.bridge-nf-call-iptables"
    say "to 1, then run this again."
  fi
  say ""
}

run_on_every_server() {
  step "meridian-node"
  pull "$NODE_IMAGE"
  write_client_env
  mesh_up
  bridge_filter
  trust_registries
  subnet="$(setting MERIDIAN_SUBNET)"
  replace_network
  if [ -n "$subnet" ] && ! docker network inspect meridian >/dev/null 2>&1; then
    # Its bridge is named for it, as meridian-node makes it: the firewall
    # lets in DNS from that bridge alone. Its MTU is under meridian0's, so
    # a container's packet for another node crosses the mesh whole.
    docker network create --subnet "$subnet" -o com.docker.network.bridge.name=meridian \
      -o com.docker.network.driver.mtu="$NETWORK_MTU" meridian >/dev/null
  fi
  # A node's proxy, which meridian-node makes, mounts them too.
  proxy_volumes
  # meridian-node also observes the server: it reads the host through /host.
  # It shares the host's PID namespace because, in an LXC, lxcfs serves
  # /proc/meminfo for the cgroup of the reader's PID-namespace init: in a
  # namespace of its own, meridian-node would read its own memory as the
  # server's. It routes services through the proxy's control socket, in the volume
  # both mount, and sets meridian0's peers.
  unit node meridian-node --wants meridian-mesh.service --pre "$(dns_ready)" --stop 30 -- --network host --pid host --cap-add NET_ADMIN \
    --env-file "$CLIENT_ENV" -e MERIDIAN_PROXY_IMAGE="$PROXY_IMAGE" -e MERIDIAN_NODE_IMAGE="$NODE_IMAGE" \
    -v /var/run/docker.sock:/var/run/docker.sock -v "$NODE_STATE:$NODE_STATE" \
    -v meridian_proxy_run:/run/meridian-proxy \
    -v /proc:/host/proc:ro \
    -v /etc/machine-id:/host/etc/machine-id:ro -v /etc/hostname:/host/etc/hostname:ro \
    "$NODE_IMAGE" run
}

# --- 5. builder -------------------------------------------------------------

builder() {
  step "Builder"
  pull "$BUILDKIT_IMAGE" "$REGISTRY_IMAGE" "$BUILDER_IMAGE"
  mkdir -p "$REGISTRY_DIR"
  touch "$REGISTRY_LOCK"
  # meridian-builder, which doesn't run as root, opens it through its group.
  chgrp "$UNPRIVILEGED" "$REGISTRY_LOCK"
  chmod 0640 "$REGISTRY_LOCK"
  # Builds run on a network of their own, its bridge named for it: they
  # reach the internet, but meridian-node's firewall keeps whatever comes in
  # on that bridge off this server, every private address (the registry,
  # the other servers, every container, the LAN) and the link-local ones
  # (node/src/network's BUILD_BRIDGE). So buildkitd asks public resolvers, never
  # one on the LAN.
  docker network inspect meridian-build >/dev/null 2>&1 ||
    docker network create -o com.docker.network.bridge.name=meridian-build meridian-build >/dev/null ||
    die "can't make Docker network meridian-build: docker network ls"
  # BuildKit listens only on its unix socket, which meridian-builder reaches
  # through the volume they share, as a member of the socket's group.
  # meridian-builder has no Docker socket: it only runs buildctl and
  # railpack, and pushes what BuildKit exports.
  unit buildkitd meridian-buildkitd -- --privileged --network meridian-build --dns 1.1.1.1 --dns 9.9.9.9 \
    -v meridian_buildkit:/var/lib/buildkit -v meridian_buildkit_run:/run/buildkit \
    "$BUILDKIT_IMAGE" --addr "$BUILDKIT_HOST" --group "$UNPRIVILEGED"
  # The registry listens on this server's loopback, where meridian-builder
  # pushes, and on its mesh address, where the nodes pull: no other
  # network reaches it, and meridian-node's firewall keeps every container
  # off it. It
  # deletes the tags meridian-builder lets go of; its garbage collector, on
  # a timer, frees their disk. It keeps no cache of which layers it holds
  # (and warns of an unknown cache type at start): the collector deletes
  # layers under the running registry, whose cache would go on taking them
  # as there, accept a pushed manifest that names one and so leave an image
  # no server can pull.
  unit registry meridian-registry --wants meridian-mesh.service -- \
    -p "127.0.0.1:$REGISTRY_PORT:5000" -p "$(setting MERIDIAN_MESH_ADDRESS):$REGISTRY_PORT:5000" \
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

# registry_gc: meridian-registry-gc.timer, which every day frees the disk
# of the images no tag holds: the registry's garbage collector, under the
# registry's lock, alone, so never during a push. It does nothing while the
# registry isn't running.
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
  systemctl enable meridian-registry-gc.timer >/dev/null 2>&1 || die "can't enable meridian-registry-gc.timer: systemctl status meridian-registry-gc.timer"
  if [ "$gc_changed" = yes ]; then
    systemctl restart meridian-registry-gc.timer
  else
    systemctl start meridian-registry-gc.timer
  fi
}

# no_builder: removes the builder's units from a server that is no longer
# a builder, as one joined again without the role is: its registry would
# go on being served on the mesh, and its builder on asking Meridian for
# builds it no longer gets. The images and the cache they kept stay on
# disk.
no_builder() {
  removed=""
  for gone in meridian-registry-gc.timer meridian-registry-gc.service meridian-builder.service meridian-registry.service meridian-buildkitd.service; do
    [ -f "/etc/systemd/system/$gone" ] || continue
    systemctl disable --now "$gone" >/dev/null 2>&1 || true
    rm -f "/etc/systemd/system/$gone"
    removed="$removed $gone"
  done
  [ -n "$removed" ] || return 0
  step "Builder"
  systemctl daemon-reload
  # Its containers went with their units: --rm.
  docker network rm meridian-build >/dev/null 2>&1 || true
  say "This server is no longer a builder: removed$removed."
  say "The images its registry held stay in $REGISTRY_DIR, and BuildKit's cache in the meridian_buildkit volume, until you remove them."
}

# --- the run ----------------------------------------------------------------

# Everything runs from here, the last line: a download cut short runs
# nothing.
main() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --role) [ $# -ge 2 ] || usage; roles="$2"; shift 2 ;;
      --join) [ $# -ge 2 ] || usage; join_url="${2%/}"; shift 2 ;;
      --url) [ $# -ge 2 ] || usage; url="${2%/}"; shift 2 ;;
      --endpoint) [ $# -ge 2 ] || usage; endpoint="$2"; shift 2 ;;
      --version) [ $# -ge 2 ] || usage; version="$2"; shift 2 ;;
      -h | --help) usage ;;
      *) die "unknown flag $1" ;;
    esac
  done

  [ -n "$roles" ] || usage
  for r in $(printf '%s' "$roles" | tr ',' ' '); do
    case "$r" in control | builder | node) ;; *) die "$r isn't a role: use control, builder or node" ;; esac
  done
  if has_role control; then
    [ -z "$join_url" ] || die "a control server runs Meridian itself; leave out --join"
    case "$url" in "" | http://?* | https://?*) ;; *) die "--url must be an http:// or https:// URL, not $url" ;; esac
  else
    [ -z "$url" ] || die "--url is for a control server; a joining server takes Meridian's address from --join"
  fi
  [ "$(id -u)" = 0 ] || die "run it as root"

  mkdir -p "$ETC_DIR"
  chmod 0700 "$ETC_DIR"
  role_set="$(printf '%s' "$roles" | tr ',' '\n' | sort -u | paste -sd, -)"

  check_system
  packages
  mesh_identity
  identity
  if [ -n "$version" ]; then
    save MERIDIAN_RELEASE "$version"
  else
    version="$(setting MERIDIAN_RELEASE)"
    if [ -n "$version" ]; then say "Release $version, as an earlier --version chose"; else version=$DEFAULT_VERSION; fi
  fi
  MERIDIAN_IMAGE="$(image meridian "$MERIDIAN_DIGEST")"
  PROXY_IMAGE="$(image meridian-proxy "$PROXY_DIGEST")"
  NODE_IMAGE="$(image meridian-node "$NODE_DIGEST")"
  BUILDER_IMAGE="$(image meridian-builder "$BUILDER_DIGEST")"

  install_docker
  check_lxc_docker
  check_ports
  if has_role control; then control; fi
  join
  run_on_every_server
  if has_role builder; then builder; else no_builder; fi

  step "Done"
  if has_role control; then
    code="$(docker exec meridian meridian setup-code 2>/dev/null || true)"
    say "Meridian:   $(setting MERIDIAN_URL)"
    say "Setup code: $code"
    case "$(setting MERIDIAN_URL)" in
      http://*)
        say ""
        say "Meridian speaks plain HTTP on 127.0.0.1:80: put HTTPS in front of it, and"
        say "run this again with --url and its https:// address."
        ;;
    esac
  else
    say "This server joined $(setting MERIDIAN_URL) as $roles."
  fi
  say "The other servers reach this one at $(setting MERIDIAN_MESH_ADDRESS), over Meridian's mesh."
  if [ -n "$endpoint" ]; then
    say "They dial it at $endpoint: let UDP ${endpoint##*:} in, in this server's firewall and its cloud's."
  else
    say "It is behind NAT: it dials the servers that have an endpoint."
  fi
}

main "$@"
