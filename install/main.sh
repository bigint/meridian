
usage() {
  die "usage: install.sh [control [--url URL] [--no-builder] [--no-node] | join URL] [--private-address IP|NAME] [--labels K=V,…] [--version V], with MERIDIAN_JOIN_TOKEN to join"
}

check_flags() {
  case "$command" in
    control)
      case "$url" in "" | http://?* | https://?*) ;; *) die "--url must be an http:// or https:// URL, not $url" ;; esac
      return 0
      ;;
    join)
      case "$join_url" in http://?* | https://?*) ;; *) die "join takes Meridian's address, an http:// or https:// URL, not $join_url" ;; esac
      [ -n "$token" ] || die "MERIDIAN_JOIN_TOKEN is required to join: copy the whole line from Servers → Add server"
      ;;
  esac
  [ -z "$url" ] || die "--url is for a control server; a joining server takes Meridian's address from its join line"
  [ "$role_flags" = no ] || die "--no-builder and --no-node are for a control server; a joining server's roles come with its join line"
}

# server_roles: sets roles, from the ones this server was installed with,
# or for a new control server from its flags. A join sets them later.
server_roles() {
  roles="$(setting MERIDIAN_ROLES)"
  case "$command" in
    control)
      want="control"
      [ "$want_builder" = no ] || want="builder,$want"
      [ "$want_node" = no ] || want="$want,node"
      if [ -z "$roles" ]; then
        roles="$want"
      elif ! has_role control; then
        die "this server joined $(setting MERIDIAN_URL) as $roles: it can't run Meridian too"
      elif [ "$role_flags" = yes ] && [ "$want" != "$roles" ]; then
        die "this server runs as $roles, set when it was installed"
      fi
      ;;
    join) ! has_role control || die "this server runs Meridian itself: it joins no other" ;;
    *) [ -n "$roles" ] || usage ;;
  esac
}

# done_message: where Meridian is, and what to do next.
done_message() {
  step "Done"
  if has_role control; then
    say "Meridian:   $(setting MERIDIAN_URL)"
    say "Setup code: $(docker exec meridian meridian setup-code 2>/dev/null || true)"
    case "$(setting MERIDIAN_URL)" in
      http://*) say "Meridian speaks plain HTTP: put HTTPS in front of it, and run this again with control --url https://…" ;;
    esac
  else
    say "This server joined $(setting MERIDIAN_URL) as $roles."
  fi
  if [ -z "$private_address" ]; then
    say "It has no private address, so it runs alone. To add servers, run this again on each with --private-address."
    return 0
  fi
  say "The other servers reach this one at ${private_name:+$private_name, }$private_address, on $interface."
  subnet="$(setting MERIDIAN_SUBNET)"
  [ -z "$subnet" ] ||
    say "Route $subnet, this server's containers, to it without SNAT: https://meridian.yoginth.com/docs/self-host/private-network"
}

# pull_images: every image this server's roles need, before anything
# changes: a release that doesn't exist, or a registry that doesn't answer,
# leaves the server as it was. The roles of a joining server come with its
# token, so the rest wait until then.
pull_images() {
  step "Images"
  pull "$NODE_IMAGE"
  [ "$command" != join ] || return 0
  ! has_role control || pull "$MERIDIAN_IMAGE" "$POSTGRES_IMAGE" "$CLICKHOUSE_IMAGE"
  ! has_role node || pull "$PROXY_IMAGE"
  ! has_role builder || pull "$BUILDKIT_IMAGE" "$REGISTRY_IMAGE" "$BUILDER_IMAGE"
}

main() {
  case "${1:-}" in
    control) command=control; shift ;;
    join)
      [ $# -ge 2 ] || usage
      command=join join_url="${2%/}"
      shift 2
      ;;
  esac
  while [ $# -gt 0 ]; do
    case "$1" in
      --url) [ $# -ge 2 ] || usage; url="${2%/}"; shift 2 ;;
      --no-builder) want_builder=no role_flags=yes; shift ;;
      --no-node) want_node=no role_flags=yes; shift ;;
      --private-address) [ $# -ge 2 ] || usage; private_address="$2"; shift 2 ;;
      --labels) [ $# -ge 2 ] || usage; labels="$2" labels_given=yes; shift 2 ;;
      --version) [ $# -ge 2 ] || usage; version="$2"; shift 2 ;;
      -h | --help) usage ;;
      *) die "unknown flag $1" ;;
    esac
  done
  check_flags
  [ "$(id -u)" = 0 ] || die "run it as root"
  check_system
  mkdir -p "$ETC_DIR"
  chmod 0700 "$ETC_DIR"
  server_roles

  packages
  private_network
  server_labels
  server_identity
  release="$version"
  if [ -z "$version" ]; then
    version="$(setting MERIDIAN_RELEASE)"
    [ -n "$version" ] || version=$DEFAULT_VERSION
  fi
  MERIDIAN_IMAGE="$(image meridian "$MERIDIAN_DIGEST")"
  PROXY_IMAGE="$(image meridian-proxy "$PROXY_DIGEST")"
  NODE_IMAGE="$(image meridian-node "$NODE_DIGEST")"
  BUILDER_IMAGE="$(image meridian-builder "$BUILDER_DIGEST")"

  install_docker
  if has_role control; then
    check_ports
    last_meridian
  fi
  pull_images
  [ -z "$release" ] || save MERIDIAN_RELEASE "$release"
  if has_role control; then
    control
  fi
  join
  run_node
  if has_role builder; then builder; else no_builder; fi
  done_message
}

# The last line: a download cut short runs nothing.
main "$@"
