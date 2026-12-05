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
#   curl -fsSL …/install.sh | MERIDIAN_JOIN_TOKEN=meridian_join_… sh -s -- --role node --join https://203.0.113.5 --pin sha256//…
#
# Flags:
#   --role R[,R…]     control, builder and node, in any mix, set when the
#                     server joins
#   --join URL        Meridian's address (not with --role control)
#   --pin P           sha256//… of Meridian's certificate, when it is self-signed
#   --version V       the release to run, default DEFAULT_VERSION below;
#                     remembered, so a later run without it stays on V
#   --public-ip IP    the IPv4 address other servers reach this one at;
#                     default the address the default route leaves from
#   --mesh-port N     the UDP port this server's WireGuard listens on, and
#                     other servers reach it at, default 51820; servers
#                     behind one NAT router each need their own, forwarded
#                     to them. Set when the server joins
#
# A joined server keeps its roles and mesh port. To change them, delete the
# server in Meridian, then run a new join line from Servers → Add server
# with the ones you want: it joins again, as a new server, on its old mesh
# port unless the line adds --mesh-port. A node keeps its container subnet
# unless another node took it meanwhile; then its apps start again on the
# new one. One that is no longer a builder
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
# Servers reach each other on UDP 51820, or each one's --mesh-port.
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
TLS_DIR=$ETC_DIR/tls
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
# WireGuard's port, where the other servers reach this one, unless
# --mesh-port says another.
DEFAULT_MESH_PORT=51820
# BuildKit's socket, in the volume buildkitd and meridian-builder share.
BUILDKIT_HOST=unix:///run/buildkit/buildkitd.sock

roles="" join_url="" pin="" version="" public_ip="" mesh_port=""
token="${MERIDIAN_JOIN_TOKEN:-}" database_url="${MERIDIAN_DATABASE_URL:-}"
# Read once: no command the installer runs needs them in its environment.
unset MERIDIAN_JOIN_TOKEN MERIDIAN_DATABASE_URL
in_lxc=no rotated=no bundled_postgres=no backup="" rejoin=no

say() { printf '%s\n' "$*"; }
step() { printf '\n== %s\n' "$*"; }
die() { printf 'meridian install: %s\n' "$*" >&2; exit 1; }

usage() {
  die "usage: install.sh --role control[,builder][,node] | builder[,node] | node [--join URL [--pin P]] [--version V] [--public-ip IP] [--mesh-port N], with MERIDIAN_JOIN_TOKEN to join and MERIDIAN_DATABASE_URL for an outside Postgres"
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

# is_ipv4 ADDRESS: whether ADDRESS is a dotted-quad IPv4 address.
is_ipv4() {
  case "$1" in "" | *[!0-9.]* | .* | *. | *..*) return 1 ;; esac
  old_ifs="$IFS"
  IFS=.
  # shellcheck disable=SC2086 # split on the dots
  set -- $1
  IFS="$old_ifs"
  [ $# -eq 4 ] || return 1
  for octet in "$@"; do
    [ ${#octet} -le 3 ] && [ "$octet" -le 255 ] || return 1
  done
}

# is_port PORT: whether PORT is a port number, 1 to 65535, written plainly.
is_port() {
  case "$1" in "" | 0* | *[!0-9]*) return 1 ;; esac
  [ ${#1} -le 5 ] && [ "$1" -le 65535 ]
}

# --- 1. the system ----------------------------------------------------------

lxc_unfit() {
  cat >&2 <<'EOF'
meridian install: this LXC container can't run Docker or WireGuard yet.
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
  # The builders' registries listen on the mesh over plain HTTP: the mesh is
  # the encryption.
  mkdir -p /etc/docker
  current='{}'
  [ -s /etc/docker/daemon.json ] && current="$(cat /etc/docker/daemon.json)"
  merged="$(printf '%s' "$current" | jq '.["insecure-registries"] = ((.["insecure-registries"] // []) + ["10.210.0.0/16"] | unique)')" ||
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
# server's proxy publishes 80 and 443, and serves only Meridian there: a
# node's publishes none, as Cloudflare reaches it through the tunnel.
check_ports() {
  if has_role control && [ -z "$(docker ps -aq --filter 'name=^meridian-proxy$')" ]; then
    for port in 80 443; do
      in_use="$(ss -Hltnp "sport = :$port")"
      [ -z "$in_use" ] || die "port $port is taken, and Meridian's proxy serves it: $in_use"
    done
  fi
  # A joined server's WireGuard holds its port already; one joining again
  # on another port needs that one free.
  joined_port="$(setting MERIDIAN_MESH_PORT)"
  if [ -z "$(setting MERIDIAN_SERVER_ID)" ] || { [ "$rejoin" = yes ] && [ "$mesh_port" != "${joined_port:-$DEFAULT_MESH_PORT}" ]; }; then
    in_use="$(ss -Hlunp "sport = :$mesh_port")"
    [ -z "$in_use" ] || die "UDP port $mesh_port is taken, and the mesh runs on it: $in_use"
  fi
  # Docker publishes its ports past ufw, and meridian-node lets containers
  # reach its private DNS past it, but the mesh's UDP port needs a rule.
  if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q '^Status: active'; then
    ufw allow "$mesh_port/udp" >/dev/null
    say "ufw: allowed UDP $mesh_port for the mesh"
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

detect_ip() {
  [ -n "$public_ip" ] || public_ip="$(setting MERIDIAN_PUBLIC_IP)"
  if [ -z "$public_ip" ]; then
    public_ip="$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -1)"
    [ -n "$public_ip" ] || die "can't tell this server's address; pass --public-ip"
    case "$public_ip" in
      10.* | 192.168.* | 172.1[6-9].* | 172.2[0-9].* | 172.3[01].* | 100.6[4-9].* | 100.[7-9][0-9].* | 100.1[01][0-9].* | 100.12[0-7].*)
        say "$public_ip is a private address. If browsers or other servers reach this server at another, run this again with --public-ip."
        ;;
    esac
  fi
  is_ipv4 "$public_ip" || die "--public-ip must be an IPv4 address, not $public_ip"
  save MERIDIAN_PUBLIC_IP "$public_ip"
}

# What meridian-node and meridian-builder need to reach Meridian, and
# nothing else: never the control plane's keys or database passwords.
write_client_env() {
  rm -f "$CLIENT_ENV.tmp"
  {
    printf 'MERIDIAN_URL=%s\n' "$(setting MERIDIAN_URL)"
    printf 'MERIDIAN_TOKEN=%s\n' "$(setting MERIDIAN_TOKEN)"
    saved_pin="$(setting MERIDIAN_PIN)"
    [ -z "$saved_pin" ] || printf 'MERIDIAN_PIN=%s\n' "$saved_pin"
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
  step "Meridian: keys and certificate"
  detect_ip
  [ -n "$(setting MERIDIAN_SECRET_KEY)" ] || save MERIDIAN_SECRET_KEY "$(openssl rand -hex 64)"
  if [ -z "$(setting MERIDIAN_SECRETS_KEY)" ]; then
    # A new key can't open the secrets the records already hold.
    ! docker volume inspect meridian_postgres >/dev/null 2>&1 ||
      die "the meridian_postgres volume holds the records, but MERIDIAN_SECRETS_KEY in $ENV_FILE is gone: restore it from that file's backup, then run this again"
    save MERIDIAN_SECRETS_KEY "$(openssl rand -base64 32)"
  fi
  mkdir -p "$TLS_DIR"
  # P-384: 256-bit curves are no longer trusted for signatures. A certificate
  # on any other curve is replaced, and every joined server needs the new
  # pin (see the end of the install).
  if [ -s "$TLS_DIR/cert.pem" ] && ! openssl x509 -in "$TLS_DIR/cert.pem" -noout -text | grep -q 'Public-Key: (384 bit)'; then
    say "Replacing the certificate with a P-384 one; joined servers need the new pin."
    rotated=yes
    rm -f "$TLS_DIR/cert.pem" "$TLS_DIR/key.pem"
  fi
  if [ ! -s "$TLS_DIR/cert.pem" ]; then
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-384 -pkeyopt ec_param_enc:named_curve -sha384 -days 3650 -nodes \
      -subj "/CN=$public_ip" -addext "subjectAltName=IP:$public_ip" \
      -keyout "$TLS_DIR/key.pem" -out "$TLS_DIR/cert.pem" >/dev/null 2>"$TLS_DIR/openssl.err" ||
      die "can't make the certificate: $(cat "$TLS_DIR/openssl.err")"
    rm -f "$TLS_DIR/openssl.err"
  fi
  # The proxy, which doesn't run as root, reads them through its group.
  chgrp "$UNPRIVILEGED" "$TLS_DIR" "$TLS_DIR/cert.pem" "$TLS_DIR/key.pem"
  chmod 0750 "$TLS_DIR"
  chmod 0640 "$TLS_DIR/cert.pem" "$TLS_DIR/key.pem"
  pin="sha256//$(openssl x509 -in "$TLS_DIR/cert.pem" -pubkey -noout | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | openssl base64 -A)"
  save MERIDIAN_PIN "$pin"
  [ -n "$(setting MERIDIAN_URL)" ] || save MERIDIAN_URL "https://$public_ip"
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
  # another node is on the mesh (its container subnet routed through wg0),
  # the node's tunnel connectors (labelled as node/src/node/tunnel.rs makes
  # them) stop before the proxy does, and start again once a new one
  # answers, as meridian-node does around replacing a node's proxy: until
  # then they would only fail this node's share of Cloudflare's requests,
  # which the other nodes' connectors take meanwhile. A lone node's keep
  # running: nothing else would take the requests, so stopping them would
  # only add their drain, and their registering with Cloudflare again, to
  # the time every site is down.
  proxy_post="" proxy_pre_stop="" proxy_watch="$TLS_DIR/cert.pem"
  if has_role node; then
    write_attach_proxy
    proxy_pre_stop="-/bin/sh -c 'ip -4 route show dev wg0 2>/dev/null | grep -q ^10[.]211[.] || exit 0; $DOCKER ps -q --filter label=meridian.tunnel.hash --filter status=running >>$TUNNEL_PAUSED; xargs -r $DOCKER stop <$TUNNEL_PAUSED >/dev/null'"
    proxy_post="-$ATTACH_PROXY" proxy_watch="$proxy_watch $ATTACH_PROXY"
  fi
  proxy_volumes
  # 80 and 443 are published for Meridian alone: the services meridian-node
  # routes through this proxy are served on its tunnel and mesh listeners
  # only, so they reach visitors through Cloudflare, never past it.
  unit proxy meridian-proxy --post "$proxy_post" --pre-stop "$proxy_pre_stop" --stop 35 --watch "$proxy_watch" -- \
    --network meridian-control -p 80:80 -p 443:443 \
    -v meridian_proxy_state:/var/lib/meridian-proxy -v meridian_proxy_run:/run/meridian-proxy -v "$TLS_DIR:/etc/meridian/tls:ro" \
    "$PROXY_IMAGE" run --fallback-cert /etc/meridian/tls/cert.pem --fallback-key /etc/meridian/tls/key.pem --edge-only meridian

  i=0
  until docker exec meridian-proxy meridian-proxy list >/dev/null 2>&1; do
    i=$((i + 1))
    [ $i -lt 60 ] || die "The proxy didn't start: journalctl -u meridian-proxy"
    sleep 1
  done
  # Meridian answers at this server's address and at its URL's host, which
  # differ once --public-ip changes or the URL names a domain.
  url_host="$(printf '%s' "$join_url" | sed -e 's|^[a-z]*://||' -e 's|[/:].*||')"
  set -- --host "$public_ip"
  [ "$url_host" = "$public_ip" ] || set -- "$@" --host "$url_host"
  docker exec meridian-proxy meridian-proxy deploy meridian --target meridian:80 "$@" --wait 120s >/dev/null ||
    die "The proxy can't reach Meridian: journalctl -u meridian-server${backup:+. The records from before the upgrade are in $backup}"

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
  check_pin="${pin:-$(setting MERIDIAN_PIN)}"
  if [ -n "$check_pin" ]; then
    set -- -k --pinnedpubkey "$check_pin"
  else
    set --
  fi
  status="$(printf 'header = "Authorization: Bearer %s"\n' "$(setting MERIDIAN_TOKEN)" |
    curl -sS -o /dev/null -w '%{http_code}' --max-time 15 -K - "$@" "${join_url:-$(setting MERIDIAN_URL)}/agent/desired" 2>/dev/null || true)"
  [ "$status" = 401 ]
}

# identity: whether this server keeps the identity it joined with, as every
# run does but a new join line on a server Meridian deleted, which joins it
# again (rejoin=yes). A kept identity keeps the roles and mesh port Meridian
# holds from when it joined. Joining again takes the roles as given, and
# --mesh-port when given: without it, the port it had, which its router may
# forward to it alone. So a server that joined with the wrong ones is
# deleted in Meridian and joined again to fix them.
identity() {
  if joined && [ -n "$token" ] && revoked; then
    rejoin=yes
  fi
  # 51820 for a server that joined before the port could be chosen.
  joined_port="$(setting MERIDIAN_MESH_PORT)"
  [ -n "$joined_port" ] || [ -z "$(setting MERIDIAN_SERVER_ID)" ] || joined_port=$DEFAULT_MESH_PORT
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
    if [ -n "$joined_port" ]; then
      [ -z "$mesh_port" ] || [ "$mesh_port" = "$joined_port" ] ||
        die "this server joined with mesh port $joined_port, and the port is set when a server joins: run this again with --mesh-port $joined_port$again"
    fi
  fi
  [ -n "$mesh_port" ] || mesh_port="${joined_port:-$DEFAULT_MESH_PORT}"
}

join() {
  step "Joining $join_url"
  if [ "$rejoin" = yes ]; then
    say "Meridian no longer knows server $(setting MERIDIAN_SERVER_ID); joining again."
  elif joined; then
    say "Already joined as server $(setting MERIDIAN_SERVER_ID); keeping that identity."
    # A new --pin is how a joined server follows Meridian's new certificate.
    [ -z "$pin" ] || save MERIDIAN_PIN "$pin"
    save MERIDIAN_ROLES "$role_set"
    save MERIDIAN_MESH_PORT "$mesh_port"
    return
  fi
  [ -n "$join_url" ] && [ -n "$token" ] || die "--join and MERIDIAN_JOIN_TOKEN are required to join"
  detect_ip
  pull "$NODE_IMAGE"
  mkdir -p "$NODE_STATE"
  chmod 0700 "$NODE_STATE"
  wg_key="$(docker run --rm -v "$NODE_STATE:$NODE_STATE" -e MERIDIAN_MESH_KEY="$NODE_STATE/wg.key" "$NODE_IMAGE" mesh-key)" ||
    die "can't make this server's WireGuard key"
  machine_id="$(cat /etc/machine-id)"
  # The token reaches jq in its environment, never its arguments.
  body="$(MERIDIAN_JOIN_TOKEN="$token" jq -nc --arg h "$(hostname)" --arg m "$machine_id" --arg ip "$public_ip" --argjson p "$mesh_port" --arg k "$wg_key" \
    '{token: env.MERIDIAN_JOIN_TOKEN, hostname: $h, machine_id: $m, public_ip: $ip, mesh_port: $p, wg_public_key: $k}')"
  if [ -n "$pin" ]; then
    set -- -k --pinnedpubkey "$pin"
  else
    set --
  fi
  # The body, with the token, goes on stdin: never in the process list.
  errors="$(mktemp)"
  if ! result="$(printf '%s' "$body" | curl -sS --fail-with-body "$@" -X POST -H 'Content-Type: application/json' --data-binary @- "$join_url/agent/join" 2>"$errors")"; then
    reason="$(printf '%s' "$result" | jq -r '.error // empty' 2>/dev/null || true)"
    [ -n "$reason" ] || reason="$(cat "$errors")"
    rm -f "$errors"
    reason="${reason%.}"
    die "Meridian at $join_url didn't take this server: ${reason:-no answer}. A join line works once, for an hour."
  fi
  rm -f "$errors"
  save MERIDIAN_URL "$join_url"
  [ -z "$pin" ] || save MERIDIAN_PIN "$pin"
  save MERIDIAN_TOKEN "$(printf '%s' "$result" | jq -r .agent_token)"
  save MERIDIAN_SERVER_ID "$(printf '%s' "$result" | jq -r .server_id)"
  save MERIDIAN_MESH_ADDRESS "$(printf '%s' "$result" | jq -r .mesh_address)"
  save MERIDIAN_ROLES "$role_set"
  save MERIDIAN_MESH_PORT "$mesh_port"
  # A server joined again may be a node no longer: it has no subnet then.
  subnet="$(printf '%s' "$result" | jq -r '.subnet // ""')"
  if [ -n "$subnet" ]; then save MERIDIAN_SUBNET "$subnet"; else forget MERIDIAN_SUBNET; fi
  say "Joined as server $(setting MERIDIAN_SERVER_ID), $(printf '%s' "$result" | jq -r .mesh_address) on the mesh."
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
replace_network() {
  docker network inspect meridian >/dev/null 2>&1 || return 0
  have="$(docker network inspect -f '{{range .IPAM.Config}}{{println .Subnet}}{{end}}' meridian | grep -m1 '^[0-9]*\.[0-9]*\.[0-9]*\.[0-9]*/[0-9]*$' || true)"
  [ "$have" != "$subnet" ] || return 0
  # Off the mesh, meridian-node makes it on Docker's own pool: only a server
  # joined again without the node role gives that one up.
  [ -n "$subnet" ] || [ "$rejoin" = yes ] || return 0
  say "The units' network is on ${have:-no subnet}, and this server's subnet is ${subnet:-none} now: replacing it."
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
    # Its bridge is named for it, as meridian-node makes it: the mesh's
    # firewall lets in DNS from that bridge alone.
    docker network create --subnet "$subnet" -o com.docker.network.bridge.name=meridian meridian >/dev/null
  fi
  # The proxy started before the network existed on a first install.
  if has_role control && has_role node; then
    "$ATTACH_PROXY" || true
  fi
  mkdir -p /var/run/wireguard
  # A node's proxy, which meridian-node makes, mounts them too.
  proxy_volumes
  # meridian-node also observes the server: it reads the host through /host.
  # It routes services through the proxy's control socket, in the volume
  # both mount.
  unit node meridian-node --stop 30 -- --network host --cap-add NET_ADMIN --device /dev/net/tun \
    --env-file "$CLIENT_ENV" -e MERIDIAN_LOGS=1 -e MERIDIAN_MESH_KEY="$NODE_STATE/wg.key" -e MERIDIAN_PROXY_IMAGE="$PROXY_IMAGE" \
    -v /var/run/docker.sock:/var/run/docker.sock -v "$NODE_STATE:$NODE_STATE" \
    -v meridian_proxy_run:/run/meridian-proxy \
    -v /var/run/wireguard:/var/run/wireguard -v /proc:/host/proc:ro \
    -v /etc/machine-id:/host/etc/machine-id:ro -v /etc/hostname:/host/etc/hostname:ro \
    "$NODE_IMAGE" run
}

# --- 5. builder -------------------------------------------------------------

builder() {
  step "Builder"
  pull "$BUILDKIT_IMAGE" "$REGISTRY_IMAGE" "$BUILDER_IMAGE"
  mesh_ip="$(setting MERIDIAN_MESH_ADDRESS)"
  mkdir -p "$REGISTRY_DIR"
  touch "$REGISTRY_LOCK"
  # meridian-builder, which doesn't run as root, opens it through its group.
  chgrp "$UNPRIVILEGED" "$REGISTRY_LOCK"
  chmod 0640 "$REGISTRY_LOCK"
  # Builds run on a network of their own, its bridge named for it: they
  # reach the internet, but meridian-node's firewall keeps whatever comes in
  # on that bridge off this server, every private address (the registry,
  # the other servers, every container, the LAN) and the link-local ones
  # (node/src/mesh's BUILD_BRIDGE). So buildkitd asks public resolvers, never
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
  # The registry listens on the mesh address only, once wg0 has it. It
  # deletes the tags meridian-builder lets go of; its garbage collector, on
  # a timer, frees their disk. It keeps no cache of which layers it holds
  # (and warns of an unknown cache type at start): the collector deletes
  # layers under the running registry, whose cache would go on taking them
  # as there, accept a pushed manifest that names one and so leave an image
  # no server can pull.
  unit registry meridian-registry --after meridian-node.service -- \
    -p "$mesh_ip:5000:5000" -e REGISTRY_STORAGE_DELETE_ENABLED=true \
    -e REGISTRY_STORAGE_CACHE_BLOBDESCRIPTOR=none \
    -v "$REGISTRY_DIR:/var/lib/registry" "$REGISTRY_IMAGE"
  unit builder meridian-builder --wants meridian-buildkitd.service --stop 30 -- --network host --env-file "$CLIENT_ENV" \
    -e BUILDKIT_HOST="$BUILDKIT_HOST" -e MERIDIAN_REGISTRY="$mesh_ip:5000" \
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
# go on taking the old mesh address, which another server may hold now,
# and its builder on asking Meridian for builds it no longer gets. The
# images and the cache they kept stay on disk.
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
      --pin) [ $# -ge 2 ] || usage; pin="$2"; shift 2 ;;
      --version) [ $# -ge 2 ] || usage; version="$2"; shift 2 ;;
      --public-ip) [ $# -ge 2 ] || usage; public_ip="$2"; shift 2 ;;
      --mesh-port) [ $# -ge 2 ] || usage; mesh_port="$2"; shift 2 ;;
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
  else
    [ -z "$database_url" ] || die "MERIDIAN_DATABASE_URL is for a control server"
  fi
  case "$database_url" in "" | postgres://* | postgresql://*) ;; *) die "MERIDIAN_DATABASE_URL must be a postgres:// URL" ;; esac
  [ -z "$public_ip" ] || is_ipv4 "$public_ip" || die "--public-ip must be an IPv4 address, not $public_ip"
  [ -z "$mesh_port" ] || is_port "$mesh_port" || die "--mesh-port must be a port, 1 to 65535, not $mesh_port"
  [ "$(id -u)" = 0 ] || die "run it as root"

  mkdir -p "$ETC_DIR"
  chmod 0700 "$ETC_DIR"
  role_set="$(printf '%s' "$roles" | tr ',' '\n' | sort -u | paste -sd, -)"

  check_system
  packages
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
    say "Pin:        $(setting MERIDIAN_PIN)"
    say "Fingerprint: $(openssl x509 -in "$TLS_DIR/cert.pem" -noout -fingerprint -sha256 | sed 's/^[^=]*=//')"
    say ""
    say "Your browser will warn about the self-signed certificate. Check that its"
    say "SHA-256 fingerprint matches the one above, then sign in with the setup code."
    if [ "$rotated" = yes ]; then
      say ""
      say "The certificate changed. On every other server, run the installer again"
      say "with its roles and --pin $(setting MERIDIAN_PIN)"
    fi
  else
    say "This server joined $(setting MERIDIAN_URL) as $roles."
  fi
  say "The other servers reach this one on UDP $mesh_port: open it to them, or forward it here on a NAT router."
}

main "$@"
