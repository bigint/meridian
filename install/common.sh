#!/bin/sh
# Meridian's installer. Run it as root on Ubuntu 22.04/24.04 or Debian 12/13.
#
#   install.sh control --url URL [--no-builder] [--no-node]   the first server
#   install.sh join URL      another server, with MERIDIAN_JOIN_TOKEN
#   install.sh               again, as installed: to upgrade
#
# Each also takes --private-address IP|NAME, --labels K=V,… and --version V, and
# remembers them. The source is install/*.sh; bin/installer joins it.
set -eu
umask 077

ETC_DIR=/etc/meridian
ENV_FILE=$ETC_DIR/meridian.env
CLIENT_ENV=$ETC_DIR/client.env
NODE_ENV=$ETC_DIR/node.env
SERVER_KEY=$ETC_DIR/server.key
NODE_STATE=/var/lib/meridian-node
# Meridian's images. A release's copy names its tag and its images' digests.
IMAGES=ghcr.io/bigint
DEFAULT_VERSION=latest
MERIDIAN_DIGEST=
PROXY_DIGEST=
NODE_DIGEST=
BUILDER_DIGEST=
# The uid and gid meridian-builder runs as: the group of BuildKit's socket
# and the registry's lock.
UNPRIVILEGED=65532

command="" roles="" join_url="" url="" version="" private_address="" private_name="" interface="" server_key=""
labels="" labels_given=no want_builder=yes want_node=yes role_flags=no
in_lxc=no backup="" rejoin=no pulled=""
token="${MERIDIAN_JOIN_TOKEN:-}"
unset MERIDIAN_JOIN_TOKEN

say() { printf '%s\n' "$*"; }
step() { printf '\n== %s\n' "$*"; }
die() { printf 'meridian install: %s\n' "$*" >&2; exit 1; }

has_role() {
  case ",$roles," in *",$1,"*) return 0 ;; esac
  return 1
}

apt_get() {
  DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 -qq "$@"
}

# wait_for SECONDS CMD...: runs CMD each second until it works, or fails.
wait_for() {
  n=$1
  shift
  i=0
  until "$@" >/dev/null 2>&1; do
    i=$((i + 1))
    [ "$i" -lt "$n" ] || return 1
    sleep 1
  done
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
  if [ "$(systemd-detect-virt -c 2>/dev/null)" = lxc ]; then
    in_lxc=yes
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

docker_failed() {
  [ "$in_lxc" = no ] || die "this LXC container can't run Docker: on its host, let it nest containers and use keyctl, then restart it"
  die "Docker won't start: journalctl -u docker"
}

install_docker() {
  if ! command -v docker >/dev/null; then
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
  wait_for 30 docker info || docker_failed
  DOCKER="$(command -v docker)"
  # In an LXC container, Docker may install and still not run a container.
  if [ "$in_lxc" = yes ]; then
    pull "$NODE_IMAGE"
    docker run --rm "$NODE_IMAGE" -version >/dev/null 2>&1 || docker_failed
  fi
}

# setting NAME [FILE]: its value in the env file (or FILE), or nothing.
setting() {
  file="${2:-$ENV_FILE}"
  [ -f "$file" ] || return 0
  sed -n "s/^$1=//p" "$file" | tail -1
}

# save NAME VALUE [FILE]: sets NAME in the env file (or FILE).
save() {
  file="${3:-$ENV_FILE}"
  [ "$(setting "$1" "$file")" != "$2" ] || return 0
  touch "$file"
  grep -v "^$1=" "$file" >"$file.tmp" || true
  printf '%s=%s\n' "$1" "$2" >>"$file.tmp"
  mv "$file.tmp" "$file"
}

# forget NAME: takes NAME out of the env file.
forget() {
  grep -q "^$1=" "$ENV_FILE" 2>/dev/null || return 0
  grep -v "^$1=" "$ENV_FILE" >"$ENV_FILE.tmp" || true
  mv "$ENV_FILE.tmp" "$ENV_FILE"
}

# password NAME FILE: NAME's value in FILE, made the first time.
password() {
  [ -n "$(setting "$1" "$2")" ] || save "$1" "$(openssl rand -hex 24)" "$2"
  setting "$1" "$2"
}

# private_network: sets private_address, private_name when it was given as a
# name, and interface, the one that holds the address. A name is looked up on
# every run and saved as given.
private_network() {
  [ -n "$private_address" ] || private_address="$(setting MERIDIAN_PRIVATE_ADDRESS)"
  [ -n "$private_address" ] || return 0
  given="$private_address"
  case "$given" in
    *[!0-9.]*)
      case "$given" in
        *[!A-Za-z0-9.-]*) die "--private-address takes an IPv4 address or a host name, not $given" ;;
      esac
      private_name="$given"
      private_address="$(getent ahostsv4 "$given" | awk '{ print $1 }' | sort -u)"
      [ -n "$private_address" ] || die "$given doesn't resolve on this server: turn on your private network's DNS here, such as MagicDNS, or give the IP"
      [ "$(printf '%s\n' "$private_address" | wc -l)" -eq 1 ] || die "$given resolves to more than one IPv4 address: give the IP"
      ;;
  esac
  interface="$(ip -o -4 address show | awk -v a="$private_address" '{ split($4, p, "/") } p[1] == a { n = $2; sub(/@.*/, "", n); print n; exit }')"
  [ -n "$interface" ] || die "no interface on this server holds $private_address${private_name:+, which $private_name resolves to}: put it on your private network first"
  case "$interface" in
    *[!A-Za-z0-9._-]*) die "$interface, which holds $private_address, isn't a name Meridian takes" ;;
  esac
  save MERIDIAN_PRIVATE_ADDRESS "$given"
}

# server_labels: saves --labels ('' forgets them), or reads the saved ones.
server_labels() {
  if [ "$labels_given" = no ]; then
    labels="$(setting MERIDIAN_LABELS)"
  elif [ -z "$labels" ]; then
    forget MERIDIAN_LABELS
  else
    save MERIDIAN_LABELS "$labels"
  fi
}

# server_identity: sets server_key, the SHA-256 of this server's secret.
server_identity() {
  if [ ! -s "$SERVER_KEY" ]; then
    secret="$(openssl rand -hex 32)" || die "can't make this server's key"
    printf '%s' "$secret" >"$SERVER_KEY.tmp"
    mv "$SERVER_KEY.tmp" "$SERVER_KEY"
  fi
  chmod 0600 "$SERVER_KEY"
  server_key="$(sha256sum <"$SERVER_KEY" | cut -d' ' -f1)"
}

# dns_ready: a command that waits up to a minute for Meridian's host to
# resolve: at boot a container can start before the resolver is set.
dns_ready() {
  dns_host="$(setting MERIDIAN_URL | sed -e 's|^[a-zA-Z]*://||' -e 's|[/:].*||')"
  case "$dns_host" in '' | '['*) return ;; esac
  printf '%s 60 /bin/sh -c "until getent hosts %s >/dev/null; do sleep 1; done"' "$(command -v timeout)" "$dns_host"
}

# current NAME: whether container NAME runs the newest pull of its image.
current() {
  [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = true ] || return 1
  image="$(docker inspect -f '{{.Config.Image}}' "$1")"
  [ "$(docker inspect -f '{{.Image}}' "$1")" = "$(docker image inspect -f '{{.Id}}' "$image" 2>/dev/null)" ]
}

# unit WHAT NAME [--wants U] [--pre CMD] [--need CMD] [--stop S] -- DOCKER_RUN_ARGS...:
# writes meridian-WHAT.service, which runs container NAME, and restarts it
# only when the unit, its image or a file it reads (--env-file, or a mount
# from /etc/meridian) changed. The container starts whether --pre works or
# not, and only once --need works: systemd tries again until then.
unit() {
  what="$1" name="$2"
  shift 2
  wants="" pre="" need="" stop=15 watch=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --pre) pre="$2"; shift 2 ;;
      --need) need="$2"; shift 2 ;;
      --wants) wants="$wants $2"; shift 2 ;;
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
    printf 'After=docker.service network-online.target%s\nRequires=docker.service\n' "$wants"
    if [ -n "$watch" ]; then
      # shellcheck disable=SC2086 # a list of paths
      printf '# Files it reads at start, by digest: %s\n' "$(cat $watch | sha256sum | cut -d' ' -f1)"
    fi
    printf '\n[Service]\nExecStartPre=-%s rm -f %s\n' "$DOCKER" "$name"
    [ -z "$pre" ] || printf 'ExecStartPre=-%s\n' "$pre"
    [ -z "$need" ] || printf 'ExecStartPre=%s\n' "$need"
    printf 'ExecStart=%s run --rm --name %s --log-opt max-size=10m --log-opt max-file=3' "$DOCKER" "$name"
    for a in "$@"; do printf ' %s' "$a"; done
    printf '\n'
    printf 'ExecStop=%s stop -t %s %s\nTimeoutStopSec=%s\n' "$DOCKER" "$stop" "$name" "$((stop + 15))"
    # Exit 78 (EX_CONFIG) is a bad setting, so the unit stops there.
    printf 'Restart=always\nRestartSec=5\nRestartPreventExitStatus=78\n\n[Install]\nWantedBy=multi-user.target docker.service\n'
  )"
  if [ "$(cat "$file" 2>/dev/null || true)" != "$text" ]; then
    printf '%s\n' "$text" >"$file"
    chmod 0644 "$file"
    systemctl daemon-reload
  elif current "$name"; then
    return 0
  fi
  systemctl enable "$service" >/dev/null 2>&1 || die "can't enable $service: systemctl status $service"
  if [ -z "$need" ]; then
    systemctl restart "$service"
  else
    systemctl restart "$service" ||
      say "$name isn't running yet, and systemd keeps trying: journalctl -u $service"
  fi
}

# pull IMAGE...: each once a run.
pull() {
  for image in "$@"; do
    case " $pulled " in *" $image "*) continue ;; esac
    docker pull -q "$image" >/dev/null || die "can't pull $image"
    pulled="$pulled $image"
  done
}

# image NAME DIGEST: Meridian's image NAME, by digest when this copy names
# the release being installed.
image() {
  if [ -n "$2" ] && [ "$version" = "$DEFAULT_VERSION" ]; then
    printf '%s/%s:%s@%s\n' "$IMAGES" "$1" "$version" "$2"
  else
    printf '%s/%s:%s\n' "$IMAGES" "$1" "$version"
  fi
}
