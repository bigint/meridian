#!/bin/sh
# Meridian's installer. Run it as root on Ubuntu 22.04/24.04 or Debian 12/13,
# a VM or a Proxmox LXC container.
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
# Every server is on your tailnet before it installs: Tailscale running and
# logged in, with MagicDNS on. Meridian, and the servers among themselves,
# reach each server at its tailnet name, so no router forwards a port to any
# server. Each node's containers have a subnet of its own, 10.211.<k>.0/24,
# which its Tailscale advertises as a subnet route: approve it in the admin
# console, or let your tailnet policy approve 10.211.0.0/16 on its own
# (autoApprovers). Every node and the control server accept the routes,
# and send only the tailnet's own addresses and the container subnets over
# the tailnet.
#
# Meridian speaks plain HTTP, on the control server's 127.0.0.1:80. A
# control server serves it on the tailnet with Tailscale Serve, at
# https://<its tailnet name>, unless --url names another address for HTTPS
# in front of it on this server (a Cloudflare Tunnel or another proxy).
# Servers reach Meridian there, checking its certificate like any HTTPS
# client. Tailscale Serve needs HTTPS certificates on in the tailnet.
#
# Flags:
#   --role R[,R…]     control, builder and node, in any mix, set when the
#                     server joins
#   --url URL         a control server: where people and servers reach
#                     Meridian, default https:// and its tailnet name;
#                     remembered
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
#   MERIDIAN_DATABASE_URL  a control server: keep Meridian's records in this
#                          Postgres instead of the one the installer runs
#
# So does where Meridian's own images come from, for a fork or a mirror:
#   MERIDIAN_IMAGES        the registry and owner they are pulled from, such
#                          as ghcr.io/acme for ghcr.io/acme/meridian-node,
#                          default DEFAULT_IMAGES below, the GHCR of the
#                          repository it was released from; remembered, so
#                          a later run without it stays there. A control
#                          server's join lines carry it to the servers
#                          that join. A release's own copy pulls its images
#                          from DEFAULT_IMAGES by digest, from anywhere
#                          else by tag.
#
# Everything runs in Docker under systemd, one unit per container,
# meridian-<what>.service. A control server runs Meridian, Postgres for its
# records and ClickHouse for its history. Settings live in
# /etc/meridian/meridian.env (0600); meridian-node and meridian-builder get
# only what they need to reach Meridian, in /etc/meridian/client.env.
#
# Running it again with the same flags pulls the images and restarts only the
# containers whose image or settings changed; it never makes new keys,
# passwords or a new identity. Before a new Meridian image starts on the
# bundled Postgres, the records are dumped to /var/lib/meridian/backups.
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
# Where a release before v0.2.1 kept Meridian's self-signed certificate.
OLD_TLS_DIR=$ETC_DIR/tls
NODE_STATE=/var/lib/meridian-node
REGISTRY_DIR=/var/lib/meridian/registry
# A push holds this file's lock, shared; the registry's garbage collector
# takes it alone, so it never runs during a push.
REGISTRY_LOCK=/var/lib/meridian/registry.lock
BACKUP_DIR=/var/lib/meridian/backups
# Attaches a control node's proxy to the units' network, at the address
# meridian-node gives the proxy it makes.
ATTACH_PROXY=/usr/local/lib/meridian/attach-proxy
# The tunnel connectors a restart of the control server's proxy paused.
TUNNEL_PAUSED=/run/meridian-tunnel-paused
# Third-party images, by digest. bin/ci checks that node/Dockerfile's
# buildctl comes from the same BuildKit; bin/dev runs the same Postgres and
# ClickHouse.
BUILDKIT_IMAGE=moby/buildkit:v0.35.1@sha256:baf6138eb8c37644800c7c913fba051e840ebb9ba13eaf92d92ef9a1712d0b4c
REGISTRY_IMAGE=registry:3@sha256:29172d09b5bc18e830ee72cb587f969766f6305b479daacab52575e1bbc27469
POSTGRES_IMAGE=postgres:18@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328
CLICKHOUSE_IMAGE=clickhouse/clickhouse-server:25.8@sha256:0152dd511befe6a2c2ef53e930726179669b08116da78500b37c51c96ff5ee77
images="${MERIDIAN_IMAGES:-}"
# Where Meridian's images come from without MERIDIAN_IMAGES.
DEFAULT_IMAGES=ghcr.io/bigint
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
# Where a builder's registry is served on the tailnet, by Tailscale Serve,
# as meridian_proto::node::REGISTRY_PORT has it; the registry itself listens
# on the builder's loopback.
REGISTRY_PORT=5000
# The units' network's MTU, tailscale0's, as meridian-node makes it.
NETWORK_MTU=1280
# BuildKit's socket, in the volume buildkitd and meridian-builder share.
BUILDKIT_HOST=unix:///run/buildkit/buildkitd.sock

roles="" join_url="" url="" version="" tailnet_name=""
token="${MERIDIAN_JOIN_TOKEN:-}" database_url="${MERIDIAN_DATABASE_URL:-}"
# Read once: no command the installer runs needs them in its environment.
unset MERIDIAN_JOIN_TOKEN MERIDIAN_DATABASE_URL
in_lxc=no bundled_postgres=no backup="" rejoin=no

say() { printf '%s\n' "$*"; }
step() { printf '\n== %s\n' "$*"; }
die() { printf 'meridian install: %s\n' "$*" >&2; exit 1; }

usage() {
  die "usage: install.sh --role control[,builder][,node] | builder[,node] | node [--url URL | --join URL] [--version V], with MERIDIAN_JOIN_TOKEN to join and MERIDIAN_DATABASE_URL for an outside Postgres"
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
meridian install: this LXC container can't run Docker or Tailscale yet.
On the Proxmox host, add these to /etc/pve/lxc/<id>.conf, then restart it:

  features: nesting=1,keyctl=1
  lxc.cgroup2.devices.allow: c 10:200 rwm
  lxc.mount.entry: /dev/net/tun dev/net/tun none bind,create=file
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
    [ -c /dev/net/tun ] || lxc_unfit
  fi
}

packages() {
  missing=""
  command -v curl >/dev/null || missing="$missing curl"
  command -v openssl >/dev/null || missing="$missing openssl"
  command -v jq >/dev/null || missing="$missing jq"
  command -v ss >/dev/null && command -v ip >/dev/null || missing="$missing iproute2"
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
    installed=no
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
    installed=yes
  fi
  systemctl enable --now docker >/dev/null 2>&1 || docker_failed
  # The builders' registries are served over HTTPS at their tailnet names: a
  # release before them listed the old mesh's plain-HTTP ones, which go.
  mkdir -p /etc/docker
  current='{}'
  [ -s /etc/docker/daemon.json ] && current="$(cat /etc/docker/daemon.json)"
  merged="$(printf '%s' "$current" | jq 'if has("insecure-registries") then .["insecure-registries"] -= ["10.210.0.0/16"] | if .["insecure-registries"] == [] then del(.["insecure-registries"]) else . end else . end')" ||
    die "/etc/docker/daemon.json isn't valid JSON"
  if [ "$merged" != "$(printf '%s' "$current" | jq .)" ]; then
    printf '%s\n' "$merged" >/etc/docker/daemon.json
    chmod 0644 /etc/docker/daemon.json
    # Docker reloads its registries in place, so a Docker that already runs
    # other containers keeps them running.
    if [ "$installed" = yes ]; then
      systemctl restart docker || docker_failed
    else
      systemctl reload docker || die "Docker didn't reload /etc/docker/daemon.json: journalctl -u docker"
    fi
  fi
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

# Ports a first install needs, before anything takes them. Only the control
# server's proxy publishes 80, and serves only Meridian there: a node's
# publishes none, as Cloudflare reaches it through the tunnel.
check_ports() {
  if has_role control && [ -z "$(docker ps -aq --filter 'name=^meridian-proxy$')" ]; then
    in_use="$(ss -Hltnp "sport = :80")"
    [ -z "$in_use" ] || die "port 80 is taken, and Meridian's proxy serves it: $in_use"
  fi
  # Docker publishes its ports past ufw, meridian-node lets containers
  # reach its private DNS past it, and Tailscale lets the tailnet in: no
  # rule of Meridian's is needed. The ones releases before made for their
  # own WireGuard, on UDP 51820, go.
  if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q '^Status: active'; then
    for port in 51820 $(setting MERIDIAN_MESH_PORT); do
      ufw delete allow "$port/udp" >/dev/null 2>&1 || true
      ufw delete allow in on tailscale0 to any port "$port" proto udp >/dev/null 2>&1 || true
    done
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

# tailnet: this server's MagicDNS name, in tailnet_name and the env file:
# where Meridian and the other servers reach it. Every server is on the
# tailnet before it installs.
tailnet() {
  join_tailnet="Put this server on your tailnet first: curl -fsSL https://tailscale.com/install.sh | sh && tailscale up"
  command -v tailscale >/dev/null || die "Tailscale isn't installed. $join_tailnet"
  status="$(tailscale status --json 2>/dev/null)" || die "Tailscale isn't running. $join_tailnet"
  [ "$(printf '%s' "$status" | jq -r '.BackendState // ""')" = Running ] || die "This server isn't on your tailnet. $join_tailnet"
  tailnet_name="$(printf '%s' "$status" | jq -r '.Self.DNSName // ""' | sed 's/\.$//')"
  [ -n "$tailnet_name" ] || die "This server has no tailnet name: turn MagicDNS on in Tailscale's admin console (DNS), then run this again"
  # What a server joining again proves it is the same machine with.
  tailscale_id="$(printf '%s' "$status" | jq -r '.Self.ID // ""')"
  [ -n "$tailscale_id" ] || die "Tailscale doesn't say this server's node ID: tailscale status --json"
  # Containers reach other nodes' containers through tailscale0: Tailscale
  # in userspace networking has none, and routes no subnet into Docker.
  ip link show tailscale0 >/dev/null 2>&1 ||
    die "Tailscale runs without its tailscale0 interface here (userspace networking): Meridian needs its kernel networking. In an LXC container, give it /dev/net/tun, then restart tailscaled"
  # Images are pulled from builders by their names, as this one's DNS
  # answers them.
  getent hosts "$tailnet_name" >/dev/null ||
    die "$tailnet_name doesn't resolve here: let Tailscale set this server's DNS (tailscale set --accept-dns=true), then run this again"
  save MERIDIAN_TAILNET_NAME "$tailnet_name"
  # Kept by releases before Meridian was the tailnet's alone.
  forget MERIDIAN_PUBLIC_IP
  forget MERIDIAN_MESH_ADDRESS
  forget MERIDIAN_MESH_PORT
}

# tailnet_rules: the routing rules meridian-node keeps (see
# node/src/network/routing.rs), set before this server accepts the tailnet's
# routes: Tailscale's table is looked up only for the container subnets and
# the tailnet's own addresses, the main table for the rest, so no other
# device's subnet route, such as an app connector's, takes this server's
# traffic.
tailnet_rules() {
  for rule in "-4 5200 to 10.211.0.0/16 lookup 52" "-4 5201 to 100.64.0.0/10 lookup 52" "-4 5202 lookup main" \
    "-6 5201 to fd7a:115c:a1e0::/48 lookup 52" "-6 5202 lookup main"; do
    # shellcheck disable=SC2086 # the rule's words
    set -- $rule
    family="$1" pref="$2"
    shift 2
    [ "$family" = -4 ] || [ -e /proc/net/if_inet6 ] || continue
    [ "$(ip "$family" rule show pref "$pref")" != "$(printf '%s:\tfrom all %s' "$pref" "$*")" ] || continue
    while ip "$family" rule del pref "$pref" 2>/dev/null; do :; done
    ip "$family" rule add pref "$pref" "$@" || die "can't add the routing rule $pref $*: ip $family rule show"
  done
}

# subnet_route: the tailnet routes this node's container subnet here, and
# a node or a control server takes the other nodes' (meridian-node's
# firewall guards both, and its routing rules keep every other route off). Tailscale advertises the subnet without
# masquerading, so a container keeps its own address on another node,
# where the proxies and the private DNS know it by that. The other routes
# this server advertises stay, an exit node too; an older container subnet
# of its own goes.
subnet_route() {
  prefs="$(tailscale debug prefs 2>/dev/null)" || die "can't read Tailscale's settings: tailscale debug prefs"
  advertised="$(printf '%s' "$prefs" | jq -r --arg s "$subnet" '[(.AdvertiseRoutes // [])[] | select((startswith("10.211.") or . == "0.0.0.0/0" or . == "::/0") | not)] + (if $s == "" then [] else [$s] end) | join(",")')"
  set -- --advertise-routes="$advertised"
  if printf '%s' "$prefs" | jq -e '(.AdvertiseRoutes // []) | index("0.0.0.0/0")' >/dev/null; then
    set -- "$@" --advertise-exit-node
  fi
  if has_role node || has_role control; then
    tailnet_rules
    set -- "$@" --accept-routes
  fi
  [ -z "$subnet" ] || set -- "$@" --snat-subnet-routes=false
  tailscale set "$@" || die "Tailscale won't take Meridian's routes: tailscale set $*"
  [ -n "$subnet" ] || return 0
  i=0
  until tailscale status --json | jq -e --arg s "$subnet" '(.Self.PrimaryRoutes // []) | index($s)' >/dev/null; do
    i=$((i + 1))
    if [ $i -ge 30 ]; then
      say "The tailnet doesn't route $subnet here yet, so no other node reaches this one's apps: approve the route in Tailscale's admin console (Machines, $tailnet_name, Edit route settings), or have your tailnet policy approve it: \"autoApprovers\": {\"routes\": {\"10.211.0.0/16\": [\"tag:<this server's tag>\"]}}."
      return 0
    fi
    sleep 1
  done
  say "The tailnet routes $subnet here."
}

# What meridian-node and meridian-builder need to reach Meridian, and
# nothing else: never the control plane's keys or database passwords.
write_client_env() {
  rm -f "$CLIENT_ENV.tmp"
  {
    printf 'MERIDIAN_URL=%s\n' "$(setting MERIDIAN_URL)"
    printf 'MERIDIAN_TOKEN=%s\n' "$(setting MERIDIAN_TOKEN)"
    printf 'MERIDIAN_TAILNET_NAME=%s\n' "$(setting MERIDIAN_TAILNET_NAME)"
  } >"$CLIENT_ENV.tmp"
  mv "$CLIENT_ENV.tmp" "$CLIENT_ENV"
}

# --- systemd units ----------------------------------------------------------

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
#   --post CMD   an ExecStartPost line
#   --pre-stop CMD  an ExecStop line, run before the container is stopped
#   --stop S     seconds docker stop gives it to finish, default 15
#   --watch F    restart it when file F changes; --env-file files always count
unit() {
  what="$1" name="$2"
  shift 2
  after="" wants="" post="" pre_stop="" stop=15 watch=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --after) after="$after $2"; shift 2 ;;
      --wants) wants="$wants $2"; after="$after $2"; shift 2 ;;
      --post) post="$2"; shift 2 ;;
      --pre-stop) pre_stop="$2"; shift 2 ;;
      --stop) stop="$2"; shift 2 ;;
      --watch) watch="$watch $2"; shift 2 ;;
      --) shift; break ;;
      *) die "unit $what: unknown option $1" ;;
    esac
  done
  previous=""
  for a in "$@"; do
    [ "$previous" != --env-file ] || watch="$watch $a"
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
    printf 'ExecStart=%s run --rm --name %s --log-opt max-size=10m --log-opt max-file=3' "$DOCKER" "$name"
    for a in "$@"; do printf ' %s' "$a"; done
    printf '\n'
    [ -z "$post" ] || printf 'ExecStartPost=%s\n' "$post"
    [ -z "$pre_stop" ] || printf 'ExecStop=%s\n' "$pre_stop"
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

# image NAME DIGEST: Meridian's image NAME of the release being installed,
# from where Meridian's images come from; by DIGEST too when that is the
# release this copy names, from the registry it was built for. A fork's or a
# mirror's copy of an image needn't have the same digest, so one from
# anywhere else goes by its tag.
image() {
  if [ -n "$2" ] && [ "$version" = "$DEFAULT_VERSION" ] && [ "$images" = "$DEFAULT_IMAGES" ]; then
    printf '%s/%s:%s@%s\n' "$images" "$1" "$version" "$2"
  else
    printf '%s/%s:%s\n' "$images" "$1" "$version"
  fi
}

# proxy_volumes: makes the proxy's volumes, for its routes and its control
# socket, and hands them to the user it runs as. A proxy from before it ran
# as that user left them root's, and stops before they change hands, with
# meridian-node, which would make it again or send it routes it would
# write as root; the unit, or meridian-node, then starts the new one. A
# node's tunnel connectors stop first, as around any replacement of its
# proxy, and meridian-node starts them again.
proxy_volumes() {
  stale=""
  for volume in meridian_proxy_state meridian_proxy_run; do
    docker volume create "$volume" >/dev/null
    dir="$(docker volume inspect -f '{{.Mountpoint}}' "$volume")"
    [ -z "$(find "$dir" ! -user "$UNPRIVILEGED" -print -quit)" ] || stale="$stale $dir"
  done
  [ -n "$stale" ] || return 0
  systemctl stop meridian-node.service 2>/dev/null || true
  if has_role control; then
    systemctl stop meridian-proxy.service 2>/dev/null || true
  elif docker inspect meridian-proxy >/dev/null 2>&1; then
    docker ps -q --filter label=meridian.tunnel.hash --filter status=running | xargs -r docker stop >/dev/null
    docker stop meridian-proxy >/dev/null
    docker rm meridian-proxy >/dev/null
  fi
  # shellcheck disable=SC2086 # a list of paths
  chown -R "$UNPRIVILEGED:$UNPRIVILEGED" $stale
}

# --- 3. control -------------------------------------------------------------

# The Postgres Meridian keeps its records in: MERIDIAN_DATABASE_URL's, or one
# this server runs. A URL given once stays until another is given.
run_postgres() {
  [ -z "$database_url" ] || save MERIDIAN_DATABASE_URL "$database_url"
  case "$(setting MERIDIAN_DATABASE_URL)" in
    "" | *@meridian-postgres:5432/*) ;;
    *)
      say "Records: the Postgres at MERIDIAN_DATABASE_URL"
      return
      ;;
  esac
  bundled_postgres=yes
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
  unit clickhouse meridian-clickhouse --stop 60 -- --network meridian-control --env-file "$CLICKHOUSE_ENV" \
    --ulimit nofile=262144:262144 -v meridian_clickhouse:/var/lib/clickhouse "$CLICKHOUSE_IMAGE"
  # /ping needs no password, so none shows in the host's process list.
  i=0
  until docker exec meridian-clickhouse wget -qO- http://127.0.0.1:8123/ping >/dev/null 2>&1; do
    i=$((i + 1))
    [ $i -lt 90 ] || die "ClickHouse didn't start: journalctl -u meridian-clickhouse"
    sleep 1
  done
}

# Dumps the bundled Postgres before a new Meridian image migrates it,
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

# write_attach_proxy: writes $ATTACH_PROXY, which attaches meridian-proxy
# to the meridian network, when there is one, waiting for the container to
# appear. Each start of the proxy is a new container, and Docker would put
# it at the lowest free address, one a unit may have left in between; the
# other nodes route this node's domains to the proxy's address and trust
# its forwarding headers, so it takes the last host of the network's
# subnet, as meridian-node makes its proxy at. It reads the subnet from the
# network, which a first install makes only after the proxy's unit.
write_attach_proxy() {
  mkdir -p "$(dirname "$ATTACH_PROXY")"
  rm -f "$ATTACH_PROXY.tmp"
  {
    printf '#!/bin/sh\n# Written by the Meridian installer.\nDOCKER=%s\nPAUSED=%s\n' "$DOCKER" "$TUNNEL_PAUSED"
    cat <<'EOF'
$DOCKER network inspect meridian >/dev/null 2>&1 || exit 0
subnet="$($DOCKER network inspect -f '{{range .IPAM.Config}}{{println .Subnet}}{{end}}' meridian | grep -m1 '^[0-9]*\.[0-9]*\.[0-9]*\.[0-9]*/[0-9]*$' || true)"
set --
if [ -n "$subnet" ] && [ "${subnet#*/}" -le 30 ]; then
  len="${subnet#*/}"
  IFS=.
  # shellcheck disable=SC2086 # split on the dots
  set -- ${subnet%/*}
  unset IFS
  hosts=$(((1 << (32 - len)) - 1))
  last=$(((($1 << 24 | $2 << 16 | $3 << 8 | $4) & ~hosts) | (hosts - 1)))
  set -- --ip "$((last >> 24 & 255)).$((last >> 16 & 255)).$((last >> 8 & 255)).$((last & 255))"
fi
attached=1
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
  if $DOCKER network connect "$@" meridian meridian-proxy 2>/dev/null ||
    $DOCKER inspect -f '{{json .NetworkSettings.Networks.meridian}}' meridian-proxy 2>/dev/null | grep -q IPAddress; then
    attached=0
    break
  fi
  sleep 1
done
# The tunnel connectors the unit's stop paused start again once the proxy
# answers, as meridian-node does around replacing a node's proxy.
for _ in $(seq 30); do
  $DOCKER exec meridian-proxy meridian-proxy list >/dev/null 2>&1 && break
  sleep 1
done
if [ -s "$PAUSED" ]; then
  xargs -r $DOCKER start <"$PAUSED" >/dev/null
fi
rm -f "$PAUSED"
exit $attached
EOF
  } >"$ATTACH_PROXY.tmp"
  chmod 0700 "$ATTACH_PROXY.tmp"
  mv "$ATTACH_PROXY.tmp" "$ATTACH_PROXY"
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
  # Meridian has no certificate of its own any more: HTTPS is in front.
  rm -rf "$OLD_TLS_DIR"
  forget MERIDIAN_PIN
  [ -z "$url" ] || save MERIDIAN_URL "$url"
  [ -n "$(setting MERIDIAN_URL)" ] || save MERIDIAN_URL "https://$tailnet_name"
  join_url="$(setting MERIDIAN_URL)"

  pull "$MERIDIAN_IMAGE" "$PROXY_IMAGE"
  docker network inspect meridian-control >/dev/null 2>&1 || docker network create meridian-control >/dev/null
  run_postgres
  run_clickhouse
  step "Meridian"
  running="$(docker inspect -f '{{.Image}}' meridian 2>/dev/null || true)"
  if [ "$bundled_postgres" = yes ] && [ -n "$running" ] && [ "$running" != "$(docker image inspect -f '{{.Id}}' "$MERIDIAN_IMAGE")" ]; then
    dump_records
  fi
  needs="--wants meridian-clickhouse.service"
  [ "$bundled_postgres" = no ] || needs="$needs --wants meridian-postgres.service"
  # shellcheck disable=SC2086 # unit's options
  unit server meridian $needs --stop 30 -- --network meridian-control --env-file "$ENV_FILE" "$MERIDIAN_IMAGE"

  # A control node's apps live on the meridian network too. Once it exists,
  # the proxy joins it on every start, always at the same address. While
  # another node serves too (its container subnet routed over the tailnet),
  # the node's tunnel connectors (labelled as node/src/node/tunnel.rs makes
  # them) stop before the proxy does, and start again once a new one
  # answers, as meridian-node does around replacing a node's proxy: until
  # then they would only fail this node's share of Cloudflare's requests,
  # which the other nodes' connectors take meanwhile. A lone node's keep
  # running: nothing else would take the requests, so stopping them would
  # only add their drain, and their registering with Cloudflare again, to
  # the time every site is down.
  proxy_post="" proxy_pre_stop="" proxy_watch=""
  if has_role node; then
    write_attach_proxy
    proxy_pre_stop="-/bin/sh -c 'ip -4 route show table 52 2>/dev/null | grep -q ^10[.]211[.] || exit 0; $DOCKER ps -q --filter label=meridian.tunnel.hash --filter status=running >>$TUNNEL_PAUSED; xargs -r $DOCKER stop <$TUNNEL_PAUSED >/dev/null'"
    proxy_post="-$ATTACH_PROXY" proxy_watch="$ATTACH_PROXY"
  fi
  proxy_volumes
  # 80 is published for Meridian alone, and on 127.0.0.1 alone, for HTTPS
  # in front on this server: the services meridian-node routes through this
  # proxy are served on its tunnel and peer listeners only, so they reach
  # visitors through Cloudflare, never past it.
  unit proxy meridian-proxy --post "$proxy_post" --pre-stop "$proxy_pre_stop" --stop 35 --watch "$proxy_watch" -- \
    --network meridian-control -p 127.0.0.1:80:80 \
    -v meridian_proxy_state:/var/lib/meridian-proxy -v meridian_proxy_run:/run/meridian-proxy \
    "$PROXY_IMAGE" run --edge-only meridian

  i=0
  until docker exec meridian-proxy meridian-proxy list >/dev/null 2>&1; do
    i=$((i + 1))
    [ $i -lt 60 ] || die "The proxy didn't start: journalctl -u meridian-proxy"
    sleep 1
  done
  # Meridian answers at its URL's host and at this server's tailnet name,
  # which differ when the URL names a domain.
  url_host="$(printf '%s' "$join_url" | sed -e 's|^[a-z]*://||' -e 's|[/:].*||')"
  set -- --host "$url_host"
  [ "$url_host" = "$tailnet_name" ] || set -- "$@" --host "$tailnet_name"
  docker exec meridian-proxy meridian-proxy deploy meridian --target meridian:80 "$@" --wait 120s >/dev/null ||
    die "The proxy can't reach Meridian: journalctl -u meridian-server${backup:+. The records from before the upgrade are in $backup}"
  # At its tailnet name, Tailscale Serve is the HTTPS in front, with the
  # tailnet's certificate.
  if [ "$join_url" = "https://$tailnet_name" ]; then
    tailscale serve --bg http://127.0.0.1:80 >/dev/null ||
      die "Tailscale Serve won't serve Meridian at $join_url: turn HTTPS certificates on in Tailscale's admin console (DNS), then run this again"
  fi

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
    curl -sS -o /dev/null -w '%{http_code}' --max-time 15 -K - "${join_url:-$(setting MERIDIAN_URL)}/agent/desired" 2>/dev/null || true)"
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

join() {
  step "Joining $join_url"
  if [ "$rejoin" = yes ]; then
    say "Meridian no longer knows server $(setting MERIDIAN_SERVER_ID); joining again."
  elif joined; then
    say "Already joined as server $(setting MERIDIAN_SERVER_ID); keeping that identity."
    # Meridian has no certificate of its own any more: HTTPS is in front.
    # meridian-node tells Meridian this server's tailnet name and address in
    # its reports.
    forget MERIDIAN_PIN
    save MERIDIAN_ROLES "$role_set"
    return
  fi
  [ -n "$join_url" ] && [ -n "$token" ] || die "--join and MERIDIAN_JOIN_TOKEN are required to join"
  pull "$NODE_IMAGE"
  mkdir -p "$NODE_STATE"
  chmod 0700 "$NODE_STATE"
  machine_id="$(cat /etc/machine-id)"
  # The token reaches jq in its environment, never its arguments.
  body="$(MERIDIAN_JOIN_TOKEN="$token" jq -nc --arg h "$(hostname)" --arg m "$machine_id" --arg t "$tailnet_name" --arg k "$tailscale_id" \
    '{token: env.MERIDIAN_JOIN_TOKEN, hostname: $h, machine_id: $m, tailnet_name: $t, tailscale_id: $k}')"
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
# meridian-node remembered of them. A proxy on it only leaves it, to be
# attached again at the new subnet's last host. The services' volumes stay.
# So does one made before the tailnet carried it, whose MTU is Docker's
# 1500, not tailscale0's: Docker can't change that either.
replace_network() {
  docker network inspect meridian >/dev/null 2>&1 || return 0
  have="$(docker network inspect -f '{{range .IPAM.Config}}{{println .Subnet}}{{end}}' meridian | grep -m1 '^[0-9]*\.[0-9]*\.[0-9]*\.[0-9]*/[0-9]*$' || true)"
  mtu="$(docker network inspect -f '{{index .Options "com.docker.network.driver.mtu"}}' meridian 2>/dev/null || true)"
  if [ "$have" = "$subnet" ]; then
    [ -n "$subnet" ] && [ "$mtu" != "$NETWORK_MTU" ] || return 0
    say "The units' network has MTU ${mtu:-1500}, and tailscale0 $NETWORK_MTU: replacing it."
  else
    # With no subnet, meridian-node makes it on Docker's own pool: only a
    # server joined again without the node role gives that one up.
    [ -n "$subnet" ] || [ "$rejoin" = yes ] || return 0
    say "The units' network is on ${have:-no subnet}, and this server's subnet is ${subnet:-none} now: replacing it."
  fi
  systemctl stop meridian-node.service 2>/dev/null || true
  proxy_id="$(docker inspect -f '{{.Id}}' meridian-proxy 2>/dev/null || true)"
  {
    docker ps -aq --no-trunc --filter label=meridian.deployment
    docker ps -aq --no-trunc --filter label=meridian.tunnel.hash
    docker ps -aq --no-trunc --filter network=meridian
  } | sort -u | grep -vx "${proxy_id:-none}" | xargs -r docker rm -f >/dev/null
  docker network disconnect -f meridian meridian-proxy >/dev/null 2>&1 || true
  docker network rm meridian >/dev/null || die "can't remove the meridian network on $have: docker network inspect meridian"
  rm -f "$NODE_STATE/state.json" "$NODE_STATE/state.json.offline" "$TUNNEL_PAUSED"
}

run_on_every_server() {
  step "meridian-node"
  pull "$NODE_IMAGE"
  write_client_env
  subnet="$(setting MERIDIAN_SUBNET)"
  replace_network
  if [ -n "$subnet" ] && ! docker network inspect meridian >/dev/null 2>&1; then
    # Its bridge is named for it, as meridian-node makes it: the firewall
    # lets in DNS from that bridge alone. Its MTU is tailscale0's, so a
    # container's packet for another node fits the tailnet whole.
    docker network create --subnet "$subnet" -o com.docker.network.bridge.name=meridian \
      -o com.docker.network.driver.mtu="$NETWORK_MTU" meridian >/dev/null
  fi
  subnet_route
  # Meridian's own WireGuard, which releases before ran beside the
  # tailnet, goes with its key.
  ip link delete wg0 >/dev/null 2>&1 || true
  rm -f "$NODE_STATE/wg.key"
  # The proxy started before the network existed on a first install.
  if has_role control && has_role node; then
    "$ATTACH_PROXY" || true
  fi
  # A node's proxy, which meridian-node makes, mounts them too.
  proxy_volumes
  # meridian-node also observes the server: it reads the host through /host.
  # It routes services through the proxy's control socket, in the volume
  # both mount, and asks tailscaled how this server stands on the tailnet,
  # on its socket, whose directory outlives tailscaled's restarts.
  unit node meridian-node --stop 30 -- --network host --cap-add NET_ADMIN \
    --env-file "$CLIENT_ENV" -e MERIDIAN_LOGS=1 -e MERIDIAN_PROXY_IMAGE="$PROXY_IMAGE" \
    -v /var/run/docker.sock:/var/run/docker.sock -v "$NODE_STATE:$NODE_STATE" \
    -v meridian_proxy_run:/run/meridian-proxy -v /var/run/tailscale:/var/run/tailscale:ro \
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
  # The registry listens on this server's loopback only, where
  # meridian-builder pushes; the nodes pull from Tailscale Serve, below. It
  # deletes the tags meridian-builder lets go of; its garbage collector, on
  # a timer, frees their disk. It keeps no cache of which layers it holds
  # (and warns of an unknown cache type at start): the collector deletes
  # layers under the running registry, whose cache would go on taking them
  # as there, accept a pushed manifest that names one and so leave an image
  # no server can pull.
  unit registry meridian-registry -- \
    -p "127.0.0.1:$REGISTRY_PORT:5000" -e REGISTRY_STORAGE_DELETE_ENABLED=true \
    -e REGISTRY_STORAGE_CACHE_BLOBDESCRIPTOR=none \
    -v "$REGISTRY_DIR:/var/lib/registry" "$REGISTRY_IMAGE"
  unit builder meridian-builder --wants meridian-buildkitd.service --stop 30 -- --network host --env-file "$CLIENT_ENV" \
    -e BUILDKIT_HOST="$BUILDKIT_HOST" -e MERIDIAN_REGISTRY="127.0.0.1:$REGISTRY_PORT" \
    -e MERIDIAN_REGISTRY_LOCK=/run/meridian/registry.lock \
    -v meridian_buildkit_run:/run/buildkit -v "$REGISTRY_LOCK:/run/meridian/registry.lock:ro" \
    "$BUILDER_IMAGE" run
  # The nodes pull at this server's tailnet name, over HTTPS with the
  # tailnet's certificate, which Tailscale Serve answers with the registry.
  tailscale serve --bg --https="$REGISTRY_PORT" "http://127.0.0.1:$REGISTRY_PORT" >/dev/null ||
    die "Tailscale Serve won't serve the registry at https://$tailnet_name:$REGISTRY_PORT: turn HTTPS certificates on in Tailscale's admin console (DNS), then run this again"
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
# go on being served on the tailnet, and its builder on asking Meridian for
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
  tailscale serve --https="$REGISTRY_PORT" off >/dev/null 2>&1 || true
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
      --version) [ $# -ge 2 ] || usage; version="$2"; shift 2 ;;
      --public-ip | --mesh-port) die "$1 is gone: every server is on the tailnet, and the others reach it at its tailnet name" ;;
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
    [ -z "$database_url" ] || die "MERIDIAN_DATABASE_URL is for a control server"
  fi
  case "$database_url" in "" | postgres://* | postgresql://*) ;; *) die "MERIDIAN_DATABASE_URL must be a postgres:// URL" ;; esac
  [ "$(id -u)" = 0 ] || die "run it as root"

  mkdir -p "$ETC_DIR"
  chmod 0700 "$ETC_DIR"
  role_set="$(printf '%s' "$roles" | tr ',' '\n' | sort -u | paste -sd, -)"

  check_system
  packages
  tailnet
  identity
  if [ -n "$version" ]; then
    save MERIDIAN_RELEASE "$version"
  else
    version="$(setting MERIDIAN_RELEASE)"
    if [ -n "$version" ]; then say "Release $version, as an earlier --version chose"; else version=$DEFAULT_VERSION; fi
  fi
  # A control server's Meridian reads it from the env file too, for the
  # join lines it shows.
  if [ -n "$images" ]; then
    images="${images%/}"
    save MERIDIAN_IMAGES "$images"
  else
    images="$(setting MERIDIAN_IMAGES)"
    if [ -n "$images" ]; then say "Images from $images, as an earlier MERIDIAN_IMAGES chose"; else images=$DEFAULT_IMAGES; fi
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
        say "Meridian speaks plain HTTP on 127.0.0.1:80. Put HTTPS in front of it, or"
        say "run this again without --url to serve it at https://$tailnet_name."
        ;;
    esac
  else
    say "This server joined $(setting MERIDIAN_URL) as $roles."
  fi
  say "The other servers reach this one at $tailnet_name, over the tailnet."
}

main "$@"
