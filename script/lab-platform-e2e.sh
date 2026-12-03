#!/usr/bin/env bash
# The platform end to end, on lab-install-e2e.sh's three boxes: a GitHub repo
# with a two-file Node app and no Dockerfile becomes a live service, a push
# deploys the change, and a rollback brings the old one back.
#
#   box-control  control,builder: Meridian, buildkitd, Railpack, the registry
#   box-node-1   node
#   box-node-2   node
#   meridian-install-github  the fake GitHub, serving a Git repository
#
# It drives Meridian's HTTP API with curl from box-node-1, pinned to
# Meridian's certificate: first run with the setup code, then the GitHub App
# manifest flow against the fake GitHub, a project and a repo service. It
# waits for the deployment to be active, then checks the generated sslip.io
# domain on the node the service runs on: Torii routes it (plain HTTP answers
# 308 to https), and the container behind Torii's route answers the app's
# body. The lab can't get a certificate for the domain from Let's Encrypt, so
# the body is read from Torii's target, not over https. It pushes a change
# (the fake GitHub sends the signed webhook) and expects the new body, then
# rolls back and expects the old body and auto-deploy paused.
# Prints "platform e2e: ok" at the end.
#
# REUSE=1 uses the boxes a KEEP=1 run of lab-install-e2e.sh left running;
# without it, that script runs first with KEEP=1 (and SKIP_BUILD passed on).
# KEEP=1 leaves everything running at the end.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
NET=meridian-install
GITHUB=meridian-install-github
GITHUB_PORT=3190
# The fake GitHub keeps the App it made here, so a rerun with REUSE=1 still
# signs pushes for the Meridian that has it.
GITHUB_STATE=meridian-install-github-state
BOXES=(box-control box-node-1 box-node-2)
CLIENT=box-node-1
BUILD_TIMEOUT="${BUILD_TIMEOUT:-1200}"
TIMEOUT="${TIMEOUT:-300}"

fail() { echo "platform e2e: FAIL: $*" >&2; exit 1; }
step() { echo "== $*"; }
command -v docker >/dev/null || fail "docker is not installed"
command -v go >/dev/null || fail "go is not installed"
command -v jq >/dev/null || fail "jq is not installed"

in_box() { local b="$1"; shift; docker exec "$b" "$@"; }

service_id=""
cleanup() {
  local rc=$?
  if [ "$rc" -ne 0 ]; then
    echo "--- box-control: meridian, kaji-build" >&2
    docker exec box-control journalctl --no-pager -n 60 -u meridian-server -u meridian-kaji-build 2>/dev/null >&2 || true
    for b in box-node-1 box-node-2; do
      echo "--- $b: kaji-node; torii list" >&2
      docker exec "$b" journalctl --no-pager -n 30 -u meridian-kaji-node 2>/dev/null >&2 || true
      docker exec "$b" docker exec torii torii list 2>/dev/null >&2 || true
    done
    echo "--- $GITHUB" >&2
    docker logs --tail 20 "$GITHUB" >&2 2>&1 || true
    if [ -n "$service_id" ]; then
      echo "--- deployments of service $service_id" >&2
      api GET "/api/services/$service_id/deployments" 2>/dev/null | jq -c '.deployments[] | {id, kind, status, error}' >&2 || true
    fi
  fi
  if [ "${KEEP:-}" != 1 ] && [ "$rc" -eq 0 ]; then
    docker rm -f -v "$GITHUB" "${BOXES[@]}" >/dev/null 2>&1 || true
    docker volume rm "$GITHUB_STATE" >/dev/null 2>&1 || true
  fi
  exit "$rc"
}
trap cleanup EXIT

if [ "${REUSE:-}" = 1 ]; then
  step "Reusing the boxes"
  for b in "${BOXES[@]}"; do
    [ "$(docker inspect -f '{{.State.Running}}' "$b" 2>/dev/null)" = true ] || fail "$b isn't running: run without REUSE=1"
  done
else
  step "Install the three boxes (lab-install-e2e.sh)"
  KEEP=1 "$ROOT/script/lab-install-e2e.sh" || fail "lab-install-e2e.sh"
  # A new Meridian makes a new App.
  docker rm -f "$GITHUB" >/dev/null 2>&1 || true
  docker volume rm "$GITHUB_STATE" >/dev/null 2>&1 || true
fi

ip_of() { docker inspect -f "{{(index .NetworkSettings.Networks \"$NET\").IPAddress}}" "$1"; }
control_ip="$(ip_of box-control)"
base="https://$control_ip"
pin="$(in_box box-control sed -n 's/^MERIDIAN_PIN=//p' /etc/meridian/meridian.env)"
[ -n "$pin" ] || fail "box-control has no MERIDIAN_PIN"

# api METHOD PATH [JSON]: Meridian's API, as a signed-in browser would call
# it, from $CLIENT with the pin and a cookie jar. Prints the body; fails on
# an error status.
api() {
  local method="$1" path="$2" body="${3:-}"
  local args=(-sS -k --pinnedpubkey "$pin" -b /tmp/platform-jar -c /tmp/platform-jar
    -H "Origin: $base" -H 'Accept: application/json' -X "$method" -w '\n%{http_code}')
  [ -z "$body" ] || args+=(-H 'Content-Type: application/json' --data "$body")
  local out code
  out="$(in_box "$CLIENT" curl "${args[@]}" "$base$path")" || return 1
  code="${out##*$'\n'}"
  out="${out%$'\n'*}"
  if [ "$code" -ge 400 ]; then
    echo "$method $path: $code $out" >&2
    return 1
  fi
  printf '%s\n' "$out"
}

step "The fake GitHub serves acme/hello, a Git repository with no Dockerfile"
arch="$(docker version --format '{{.Server.Arch}}')"
build_dir="$(mktemp -d)"
(cd "$ROOT/server" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "$build_dir/fake-github" ./cmd/fake-github) || fail "build fake-github"
cat >"$build_dir/Dockerfile" <<'EOF'
FROM alpine:3.22
RUN apk add --no-cache git
COPY fake-github /usr/local/bin/fake-github
EOF
docker build -q -t meridian-install-github "$build_dir" >/dev/null || fail "build the fake GitHub's image"
rm -rf "$build_dir"
docker rm -f "$GITHUB" >/dev/null 2>&1 || true
docker run -d --name "$GITHUB" --network "$NET" -v "$GITHUB_STATE:/state" --entrypoint sh meridian-install-github -c '
  set -e
  mkdir -p /repo && cd /repo
  git init -q -b main
  git config user.name Lab && git config user.email lab@example.com
  printf "%s\n" "{ \"name\": \"hello\", \"private\": true, \"scripts\": { \"start\": \"node server.js\" } }" >package.json
  printf "%s\n" "require(\"node:http\").createServer((_, res) => res.end(\"one\\n\")).listen(process.env.PORT || 8080)" >server.js
  git add . && git commit -qm "Say one"
  exec fake-github -addr 0.0.0.0:'"$GITHUB_PORT"' -repo acme/hello=/repo -state /state/app.json' >/dev/null
github_ip="$(ip_of "$GITHUB")"
deadline=$((SECONDS + 30))
until docker logs "$GITHUB" 2>&1 | grep -q 'fake-github listening'; do
  [ $SECONDS -lt $deadline ] || fail "the fake GitHub didn't start: $(docker logs "$GITHUB" 2>&1 | tail -5)"
  sleep 1
done
echo "   http://$github_ip:$GITHUB_PORT/"

step "Meridian reads GitHub from the fake"
in_box box-control sh -c "grep -v '^GITHUB_API_URL=' /etc/meridian/meridian.env >/tmp/env && echo 'GITHUB_API_URL=http://$github_ip:$GITHUB_PORT/' >>/tmp/env && cat /tmp/env >/etc/meridian/meridian.env && rm /tmp/env"
in_box box-control systemctl restart meridian-server
deadline=$((SECONDS + 120))
until in_box "$CLIENT" curl -fsS -o /dev/null -k --pinnedpubkey "$pin" "$base/up" 2>/dev/null; do
  [ $SECONDS -lt $deadline ] || fail "Meridian didn't come back after the restart"
  sleep 2
done

step "First run with the setup code"
code="$(in_box box-control docker exec meridian meridian setup-code)" || fail "setup-code"
in_box "$CLIENT" rm -f /tmp/platform-jar
if [ "$(api GET /api/first_run | jq -r .open)" = true ]; then
  api POST /api/first_run "$(jq -nc --arg c "$code" '{setup_code: $c, name: "Lab", email_address: "lab@example.com", password: "lab-password-123"}')" >/dev/null ||
    fail "first run"
else
  api POST /api/session '{"email_address":"lab@example.com","password":"lab-password-123"}' >/dev/null || fail "sign in"
fi
api GET /api/session >/dev/null || fail "not signed in"

step "Create the GitHub App with the manifest flow"
if [ "$(api GET /api/github | jq -r .connected)" != true ]; then
  gh="$(api GET /api/github)" || fail "GET /api/github"
  create_url="$(printf '%s' "$gh" | jq -r .create_url)"
  manifest="$(printf '%s' "$gh" | jq -r .manifest)"
  [ "$(printf '%s' "$manifest" | jq -r .hook_attributes.url)" = "$base/github/webhook" ] || fail "the manifest's webhook isn't $base/github/webhook: $manifest"
  # The browser posts the manifest to GitHub, which redirects to Meridian's
  # callback with a code.
  callback="$(in_box "$CLIENT" curl -sS -o /dev/null -w '%{redirect_url}' --data-urlencode "manifest=$manifest" "$create_url")"
  case "$callback" in "$base/github/callback?"*) ;; *) fail "GitHub redirected to $callback" ;; esac
  install="$(in_box "$CLIENT" curl -sS -k --pinnedpubkey "$pin" -o /dev/null -w '%{http_code} %{redirect_url}' "$callback")"
  case "$install" in "303 http://$github_ip:$GITHUB_PORT/apps/"*/installations/new) ;; *) fail "the callback answered $install" ;; esac
fi
repos="$(api GET /api/github/repos)" || fail "GET /api/github/repos"
installation="$(printf '%s' "$repos" | jq -r '.repos[] | select(.full_name == "acme/hello") | .installation_id')"
[ -n "$installation" ] && [ "$installation" != 0 ] || fail "acme/hello isn't among the App's repositories: $repos"
echo "   acme/hello in installation $installation"

step "A project and a service from acme/hello"
project="$(api POST /api/projects "{\"name\":\"lab-$$\"}" | jq -r .id)" || fail "create the project"
created="$(api POST "/api/projects/$project/services" "$(jq -nc --argjson i "$installation" \
  '{name: "hello", source: {kind: "repo", repo: "acme/hello", branch: "main", installation_id: $i}}')")" || fail "create the service"
service_id="$(printf '%s' "$created" | jq -r .id)"
first="$(printf '%s' "$created" | jq -r .deployment_id)"
echo "   service $service_id, deployment $first"

# wait_active ID: waits until deployment ID is active; fails if it ends
# otherwise.
wait_active() {
  local id="$1" limit="$2" status deadline=$((SECONDS + $2)) last=""
  while :; do
    status="$(api GET "/api/services/$service_id/deployments" | jq -r --argjson id "$id" '.deployments[] | select(.id == $id) | .status')" || status=""
    [ "$status" = "$last" ] || { echo "   deployment $id: $status"; last="$status"; }
    case "$status" in
      active) return 0 ;;
      failed | cancelled | removed)
        api GET "/api/deployments/$id/build-log" 2>/dev/null | jq -r .log | tail -30 >&2 || true
        fail "deployment $id is $status" ;;
    esac
    [ $SECONDS -lt $deadline ] || fail "deployment $id isn't active after ${limit}s: $status"
    sleep 5
  done
}

# check_body WANT: the generated domain routes through the node's Torii, and
# the container behind the route answers WANT.
check_body() {
  local want="$1" detail domain node_ip node target host port ip got deadline=$((SECONDS + TIMEOUT))
  detail="$(api GET "/api/services/$service_id")"
  domain="$(printf '%s' "$detail" | jq -r .domain)"
  [ -n "$domain" ] && [ "$domain" != null ] || fail "the service has no domain: $detail"
  # <service>-<project>-<hex>.<a-b-c-d>.sslip.io
  node_ip="$(printf '%s' "$domain" | sed -n 's/^[^.]*\.\([0-9]*-[0-9]*-[0-9]*-[0-9]*\)\.sslip\.io$/\1/p' | tr - .)"
  node=""
  for b in box-node-1 box-node-2 box-control; do
    [ "$(ip_of "$b")" = "$node_ip" ] && node="$b"
  done
  [ -n "$node" ] || fail "no box has $node_ip, the address in $domain"
  until got="$(in_box "$CLIENT" curl -sS -o /dev/null -w '%{http_code} %{redirect_url}' --resolve "$domain:80:$node_ip" "http://$domain/")" &&
    [ "$got" = "308 https://$domain/" ]; do
    [ $SECONDS -lt $deadline ] || fail "http://$domain/ on $node_ip answered $got, not a 308 to https"
    sleep 2
  done
  until target="$(in_box "$node" docker exec torii torii list | awk -v s="svc-$service_id-web" -v d="$domain" '$1 == s && $3 == d && $4 == "tls" {print $2}')" &&
    [ -n "$target" ] && host="${target%:*}" && port="${target##*:}" &&
    ip="$(in_box "$node" docker inspect -f '{{(index .NetworkSettings.Networks "meridian").IPAddress}}' "$host" 2>/dev/null)" &&
    got="$(in_box "$node" curl -fsS --max-time 5 "http://$ip:$port/")" && [ "$got" = "$want" ]; do
    [ $SECONDS -lt $deadline ] || fail "$domain on $node: Torii's target ${target:-none} answered ${got:-nothing}, not $want"
    sleep 2
  done
  echo "   $domain on $node ($node_ip): 308 to https; $target says $want"
}

step "The first build (Railpack) goes live"
wait_active "$first" "$BUILD_TIMEOUT"
check_body one

step "A push deploys the change"
pushed="$(docker exec "$GITHUB" sh -c '
  cd /repo && sed -i "s/one/two/" server.js && git commit -qam "Say two" &&
  wget -qO- --post-data= http://127.0.0.1:'"$GITHUB_PORT"'/_fake/push')" || fail "push: $pushed"
[ "$(printf '%s' "$pushed" | jq -r .delivered)" = 202 ] || fail "the webhook wasn't accepted: $pushed"
head="$(printf '%s' "$pushed" | jq -r .head)"
deadline=$((SECONDS + 60))
until second="$(api GET "/api/services/$service_id/deployments" | jq -r --arg h "$head" '[.deployments[] | select(.commit_sha == $h and .kind == "push")][0].id // empty')" && [ -n "$second" ]; do
  [ $SECONDS -lt $deadline ] || fail "the push of $head queued no deployment"
  sleep 2
done
echo "   deployment $second for $head"
wait_active "$second" "$BUILD_TIMEOUT"
check_body two

step "Rolling back brings the first deployment back"
back="$(api POST "/api/deployments/$first/rollback" | jq -r .id)" || fail "rollback"
wait_active "$back" "$TIMEOUT"
check_body one
[ "$(api GET "/api/services/$service_id" | jq -r .auto_deploy_paused)" = true ] || fail "auto-deploy isn't paused after the rollback"

echo "platform e2e: ok"
