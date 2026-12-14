
# --- meridian-node: on every server, it runs and watches the containers ----

# Docker pulls from the builders' registries over plain HTTP.
TRUSTED_REGISTRIES='["172.16.0.0/12","192.168.0.0/16","100.64.0.0/10"]'

trust_registries() {
  daemon=/etc/docker/daemon.json
  config="$(cat "$daemon" 2>/dev/null || true)"
  [ -n "$config" ] || config='{}'
  old="$(printf '%s' "$config" | jq -c . 2>/dev/null)" || die "$daemon isn't JSON: fix it, then run this again"
  new="$(printf '%s' "$old" | jq -c --argjson want "$TRUSTED_REGISTRIES" \
    '(."insecure-registries" // []) as $have | ."insecure-registries" = $have + ($want - $have)')"
  [ "$new" != "$old" ] || return 0
  printf '%s' "$new" | jq . >"$daemon.tmp"
  chmod 0644 "$daemon.tmp"
  mv "$daemon.tmp" "$daemon"
  systemctl reload docker || die "Docker won't take $daemon: journalctl -u docker"
}

# What meridian-node and meridian-builder need to reach Meridian, and no
# other secret.
write_client_env() {
  printf 'MERIDIAN_URL=%s\nMERIDIAN_TOKEN=%s\n' "$(setting MERIDIAN_URL)" "$(setting MERIDIAN_TOKEN)" >"$CLIENT_ENV.tmp"
  mv "$CLIENT_ENV.tmp" "$CLIENT_ENV"
}

# replace_network: a server that joined again may have another subnet, or
# none. Docker can't move a network, so it goes, with its containers;
# Meridian starts them again. Volumes stay.
replace_network() {
  [ "$rejoin" = yes ] || return 0
  docker network inspect meridian >/dev/null 2>&1 || return 0
  have="$(docker network inspect -f '{{range .IPAM.Config}}{{println .Subnet}}{{end}}' meridian | grep -m1 '^[0-9.]*/[0-9]*$' || true)"
  [ "$have" != "$subnet" ] || return 0
  say "The containers' network is on ${have:-no subnet}, and this server's subnet is ${subnet:-none} now: replacing it."
  systemctl stop meridian-node.service 2>/dev/null || true
  {
    docker ps -aq --no-trunc --filter label=meridian.deployment
    docker ps -aq --no-trunc --filter label=meridian.tunnel.hash
    docker ps -aq --no-trunc --filter label=meridian.proxy
    docker ps -aq --no-trunc --filter network=meridian
  } | sort -u | xargs -r docker rm -f >/dev/null
  docker network rm meridian >/dev/null || die "can't remove the meridian network: docker network inspect meridian"
  rm -f "$NODE_STATE/state.json" "$NODE_STATE/state.json.offline"
}

# bridge_filter: shows iptables what passes between containers on one
# bridge, which meridian-node's rules need to keep projects apart.
bridge_filter() {
  bf_key=/proc/sys/net/bridge/bridge-nf-call-iptables
  mkdir -p /etc/modules-load.d /etc/sysctl.d
  if modprobe br_netfilter 2>/dev/null; then
    printf 'br_netfilter\n' >/etc/modules-load.d/meridian.conf
  fi
  if [ -e "$bf_key" ]; then
    printf 'net.bridge.bridge-nf-call-iptables = 1\n' >/etc/sysctl.d/90-meridian.conf
    echo 1 2>/dev/null >"$bf_key" || true
  fi
  [ "$(cat "$bf_key" 2>/dev/null || true)" = 1 ] && return 0
  say ""
  say "WARNING: projects on this server can reach each other's containers."
  say "Load br_netfilter and set net.bridge.bridge-nf-call-iptables to 1"
  say "(on the host, for an LXC container), then run this again."
  say ""
}

# run_node: meridian-node reads the host through /host, shares its PID
# namespace (so in an LXC it reads the server's memory, not its own) and
# reaches the proxy through the volume they share.
run_node() {
  step "meridian-node"
  pull "$NODE_IMAGE"
  write_client_env
  bridge_filter
  trust_registries
  subnet="$(setting MERIDIAN_SUBNET)"
  replace_network
  set --
  [ -z "$interface" ] || set -- -e MERIDIAN_PRIVATE_INTERFACE="$interface"
  [ -z "$labels" ] || set -- "$@" -e MERIDIAN_LABELS="$labels"
  unit node meridian-node --pre "$(dns_ready)" --stop 30 -- --network host --pid host --cap-add NET_ADMIN \
    --env-file "$CLIENT_ENV" -e MERIDIAN_PROXY_IMAGE="$PROXY_IMAGE" -e MERIDIAN_NODE_IMAGE="$NODE_IMAGE" "$@" \
    -v /var/run/docker.sock:/var/run/docker.sock -v "$NODE_STATE:$NODE_STATE" \
    -v meridian_proxy_run:/run/meridian-proxy \
    -v /proc:/host/proc:ro \
    -v /etc/machine-id:/host/etc/machine-id:ro -v /etc/hostname:/host/etc/hostname:ro \
    "$NODE_IMAGE" run
}
