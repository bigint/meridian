#!/usr/bin/env bash
# Deploys lab/kaji/shop.yml to the lab with Kaji and checks that the switch
# from one version to the next drops no request, that a version failing its
# health check leaves the old one serving, and that the containers carry the
# names and labels Meridian's agent reads. Run it with bin/lab kaji, which
# starts the lab and pushes the images first. Prints PASS or FAIL: <why>.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SECRETS="$ROOT/lab/.secrets"
CONFIG=lab/kaji/shop.yml
KAJI_BIN="${KAJI_BIN:-$ROOT/lab/kaji/.bin/kaji}"
TORII_IMAGE="${TORII_IMAGE:-open-registry:5000/meridian-torii:lab}"
SERVERS=(use1-az1-node-01 euc1-az1-node-01) # the hosts in shop.yml
PROBE="meridian-lab-${SERVERS[0]}-1"        # the server whose Torii the loop goes through

fail() { echo "FAIL: $*"; exit 1; }
[ -x "$KAJI_BIN" ] || fail "no kaji binary at $KAJI_BIN; run bin/lab kaji"

KAJI_SSH_KEY="$(cat "$SECRETS/id_ed25519")"
LAB_REGISTRY_PASSWORD="$(cat "$SECRETS/registry_password")"
export KAJI_SSH_KEY LAB_REGISTRY_PASSWORD

# The servers publish no SSH port, so kaji runs in a container on the lab
# network, with the repository mounted read-only.
kaji() {
  docker run --rm --network meridian-lab -e KAJI_SSH_KEY -e LAB_REGISTRY_PASSWORD \
    -v "$ROOT:/repo:ro" -v "$KAJI_BIN:/usr/local/bin/kaji:ro" -w /repo \
    alpine:latest kaji "$@"
}
deploy() { kaji deploy -c "$CONFIG" --version "$1" --torii-image "$TORII_IMAGE" --holder lab-smoke; }

# GET / on a server through its Torii: "<status> <body>".
get() {
  docker exec "meridian-lab-$1-1" sh -c \
    'b="$(curl -s --max-time 5 -o /tmp/smoke-body -w "%{http_code}" -H "Host: shop.lab.test" http://localhost/)"; echo "$b $(cat /tmp/smoke-body 2>/dev/null)"'
}

echo "== Torii at $TORII_IMAGE"
kaji torii upgrade -c "$CONFIG" --torii-image "$TORII_IMAGE" || fail "kaji torii upgrade exited $?"

echo "== Deploy a"
deploy a || fail "deploying a exited $?"
for s in "${SERVERS[@]}"; do
  [ "$(get "$s")" = "200 A" ] || fail "$s does not answer 200 A after deploying a: $(get "$s")"
done

echo "== Request loop through $PROBE, then deploy b"
docker exec "$PROBE" sh -c 'rm -f /tmp/smoke-stop /tmp/smoke-log'
docker exec -d "$PROBE" sh -c '
  while [ ! -e /tmp/smoke-stop ]; do
    s="$(curl -s --max-time 5 -o /tmp/smoke-loop-body -w "%{http_code}" -H "Host: shop.lab.test" http://localhost/)"
    echo "$s $(cat /tmp/smoke-loop-body 2>/dev/null)" >> /tmp/smoke-log
    rm -f /tmp/smoke-loop-body
    sleep 0.02
  done
  touch /tmp/smoke-done'
sleep 2
deploy b || { docker exec "$PROBE" touch /tmp/smoke-stop; fail "deploying b exited $?"; }
sleep 2
docker exec "$PROBE" sh -c 'touch /tmp/smoke-stop; i=0; while [ ! -e /tmp/smoke-done ] && [ $i -lt 50 ]; do sleep 0.2; i=$((i+1)); done; rm -f /tmp/smoke-done'
log="$(docker exec "$PROBE" cat /tmp/smoke-log)"
total="$(wc -l <<< "$log" | tr -d ' ')"
echo "requests: $total"
echo "statuses:"; cut -d' ' -f1 <<< "$log" | sort | uniq -c
echo "bodies:"; cut -d' ' -f2- <<< "$log" | sort | uniq -c
bad="$(grep -vc '^200 ' <<< "$log" || true)"
[ "$bad" -eq 0 ] || fail "$bad of $total requests were not 200 during the switch"
grep -q '^200 A$' <<< "$log" || fail "the loop never saw A"
last="$(tail -n 5 <<< "$log" | sort -u)"
[ "$last" = "200 B" ] || fail "the last responses are not all B: $last"
for s in "${SERVERS[@]}"; do
  [ "$(get "$s")" = "200 B" ] || fail "$s does not answer 200 B after deploying b: $(get "$s")"
done

echo "== Deploy broken (no /up), expecting exit 1"
set +e
deploy broken
code=$?
set -e
echo "kaji exited $code"
[ "$code" -eq 1 ] || fail "deploying broken exited $code, want 1"
for s in "${SERVERS[@]}"; do
  [ "$(get "$s")" = "200 B" ] || fail "$s does not answer 200 B after the broken deploy: $(get "$s")"
done

# Meridian's agent (agent/snapshot.go classify) knows an app container by its
# service and role labels, and reads the version from the name
# <service>-<role>[-<destination>]-<version>. A container with no service
# label, like torii, is not taken for an accessory.
echo "== Names and labels on ${SERVERS[0]}"
listing="$(docker exec "$PROBE" docker ps -a --format \
  '{{.Names}}|{{.Label "service"}}|{{.Label "role"}}|{{.Label "destination"}}|{{.Label "meridian.version"}}|{{.State}}')"
# '|', not a tab: read would merge the empty fields between tabs.
printf 'NAME|SERVICE|ROLE|DESTINATION|VERSION|STATE\n%s\n' "$listing" | sed 's/||/|-|/g; s/||/|-|/g' | column -t -s '|'
running_app=""
while IFS='|' read -r name service role destination version state; do
  case "$name" in
    torii) [ -z "$service" ] || fail "torii has a service label ($service): the agent would take it for an accessory" ;;
    kaji-lock-*) fail "the deploy lock $name is still there" ;;
    *_replaced_*) ;;
    *)
      [ -n "$service" ] && [ -n "$role" ] || fail "$name lacks the service or role label"
      prefix="$service-$role-"
      [ -z "$destination" ] || prefix="$service-$role-$destination-"
      [[ $name == "$prefix"* ]] || fail "$name does not start with $prefix"
      [ "${name#"$prefix"}" = "$version" ] || fail "$name: version from the name (${name#"$prefix"}) is not meridian.version ($version)"
      [ "$version" != broken ] || fail "the broken container $name was not removed"
      [ "$state" != running ] || running_app="$running_app $name"
      ;;
  esac
done <<< "$listing"
[ "$running_app" = " shop-web-b" ] || fail "running app containers are$running_app, want shop-web-b"

echo PASS
