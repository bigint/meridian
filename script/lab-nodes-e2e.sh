#!/usr/bin/env bash
# Deploys lab/kaji/hello.yml through kaji node, end to end: Meridian's HTTP API
# for everything Meridian does, the test infra repository on GitHub for the
# config, and docker exec into the lab servers to see what they serve.
#
# It switches the test project to nodes, sets HELLO_SECRET, deploys hello v1
# and v2, rotates the secret and redeploys, then removes hello from Git and
# waits until both servers have removed it. On success it puts the project
# back in the deploy mode it had, and on a failure too. It stops at the first
# failed check.
#
# Before it: bin/dev (with GITHUB_TOKEN), bin/lab up, bin/lab agents and
# bin/lab nodes. Prints "nodes e2e: ok" at the end.
#
# KEEP=1 stops after the rotation and leaves hello running on both servers,
# with the project in nodes mode, to look at in Meridian.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SECRETS="$ROOT/lab/.secrets"
API="${MERIDIAN_API:-http://localhost:3000}"
REPO="${LAB_REPO:-bigint/meridian-infra-test}"
DB="${MERIDIAN_DATA_DIR:-$ROOT/storage/dev}/production.sqlite3"
CONFIG=deploy/hello.yml
VERSION_FILE=deploy/hello.version
SERVERS=(use1-az1-node-01 euc1-az1-node-01) # the hosts in lab/kaji/hello.yml
TIMEOUT="${TIMEOUT:-180}"

fail() { echo "nodes e2e: FAIL: $*" >&2; exit 1; }
step() { echo "== $*"; }
for tool in curl jq gh sqlite3 docker; do
  command -v "$tool" >/dev/null || fail "$tool is not installed"
done

# --- Meridian's API ----------------------------------------------------------

jar="$(mktemp)"
body="$(mktemp)"
# Set once the project's mode is known: what restore puts back.
project="" mode="" project_detail=""

# restore puts the project back in the mode it started in, when it was
# switched. It runs on every exit too, so a failed check never leaves the
# project in nodes mode; it returns 1 when Meridian refuses.
restore() {
  [ -n "$mode" ] && [ "$mode" != nodes ] || return 0
  local data status
  data="$(jq -c --arg m "$mode" '{name, repo_full_name, default_branch, installation_id, config_globs, direct_commits, deploy_mode: $m}' <<< "$project_detail")"
  status="$(curl -sS -o /dev/null -w '%{http_code}' -b "$jar" -c "$jar" -X PUT -H "Origin: $API" \
    -H 'Content-Type: application/json' --data "$data" "$API/api/projects/$project" 2>/dev/null)" || status=000
  if [ "$status" = 200 ]; then
    echo "== Put project $project back in $mode mode"
  else
    echo "nodes e2e: WARNING: could not put project $project back in $mode mode (HTTP $status); do it in its settings" >&2
    mode=""
    return 1
  fi
  mode=""
}
cleanup() {
  local rc=$?
  restore || true
  rm -f "$jar" "$body"
  exit "$rc"
}
trap cleanup EXIT

# api METHOD PATH [JSON]: the response body on stdout; fails on a status
# other than 2xx or 304, naming the status and Meridian's error.
api() {
  local status
  status="$(curl -sS -o "$body" -w '%{http_code}' -b "$jar" -c "$jar" -X "$1" \
    -H "Origin: $API" -H 'Content-Type: application/json' ${3:+--data "$3"} "$API$2")" ||
    fail "$1 $2: can't reach Meridian at $API"
  case "$status" in
    2??) cat "$body" ;;
    *) fail "$1 $2 answered $status: $(jq -r '.error? // .' "$body" 2>/dev/null || cat "$body")" ;;
  esac
}

sync_project() { api POST "/api/projects/$project/sync" >/dev/null; }

app_detail() { api GET "/api/apps/$app"; }

# --- the infra repository ----------------------------------------------------

# The file's blob SHA, or nothing when it isn't there.
file_sha() {
  local out
  out="$(gh api "repos/$REPO/contents/$1?ref=$branch" --jq .sha 2>/dev/null)" || return 0
  echo "$out"
}

put_file() { # PATH LOCAL_FILE MESSAGE
  local sha
  sha="$(file_sha "$1")"
  gh api -X PUT "repos/$REPO/contents/$1" -f message="$3" -f branch="$branch" \
    -f content="$(base64 < "$2" | tr -d '\n')" ${sha:+-f sha="$sha"} --jq .commit.sha >/dev/null ||
    fail "can't write $1 in $REPO"
}

delete_file() { # PATH MESSAGE; nothing when it isn't there
  local sha
  sha="$(file_sha "$1")"
  [ -n "$sha" ] || return 0
  gh api -X DELETE "repos/$REPO/contents/$1" -f message="$2" -f branch="$branch" -f sha="$sha" \
    --jq .commit.sha >/dev/null || fail "can't delete $1 in $REPO"
}

# --- the lab servers ---------------------------------------------------------

# GET / for hello.lab through a server's Torii: "<status> <body>".
serve() {
  docker exec "meridian-lab-$1-1" sh -c \
    'b="$(curl -s --max-time 5 -o /tmp/hello-body -w "%{http_code}" -H "Host: hello.lab" "http://$(hostname)/")"; echo "$b $(cat /tmp/hello-body 2>/dev/null)"; rm -f /tmp/hello-body'
}

expect_serving() { # BODY
  local s got
  for s in "${SERVERS[@]}"; do
    got="$(serve "$s")"
    [ "$got" = "200 $1" ] || fail "$s answers \"$got\" for hello.lab, not \"200 $1\""
  done
  echo "   both servers answer 200 $1"
}

# --- waiting -----------------------------------------------------------------

# wait_release VERSION: until a sync has the app's newest release at VERSION.
wait_release() {
  local deadline=$((SECONDS + 60)) n=0
  until [ "$(app_detail | jq -r '.release.version // ""')" = "$1" ]; do
    [ $SECONDS -lt $deadline ] || fail "hello's newest release is not $1 after 60s of syncs"
    n=$((n + 1))
    [ $((n % 5)) -ne 0 ] || sync_project
    sleep 2
  done
}

# wait_deployed VERSION BEFORE: until the app's newest deploy, made after
# BEFORE (the created_at of the deploy before it), has succeeded at VERSION,
# and every server reports succeeded at it.
wait_deployed() {
  local deadline=$((SECONDS + TIMEOUT)) detail deploy units
  while :; do
    detail="$(app_detail)"
    deploy="$(jq -r '.current_deploy | if . == null then "none" else [.created_at, .version, .state_label, .tone] | join("\t") end' <<< "$detail")"
    units="$(jq -r '[.units[] | "\(.server)=\(.status)@\(.version // "-")"] | sort | join(" ")' <<< "$detail")"
    if jq -e '[.units[] | select(.status == "failed")] | length > 0' <<< "$detail" >/dev/null; then
      fail "a server failed hello $1: $(jq -r '[.units[] | select(.status == "failed") | "\(.server): \(.error // "")"] | join("; ")' <<< "$detail")"
    fi
    IFS=$'\t' read -r created version label tone <<< "$deploy"
    if [ "$created" != "$2" ] && [ "$created" != none ]; then
      [ "$tone" != bad ] || fail "hello's deploy of $version ended $label; units: $units"
      if [ "$version" = "$1" ] && [ "$label" = Success ] &&
        jq -e --arg v "$1" --argjson n "${#SERVERS[@]}" \
          '(.units | length) == $n and all(.units[]; .status == "succeeded" and .version == $v)' <<< "$detail" >/dev/null; then
        echo "   deploy $version: $label; $units"
        return
      fi
    fi
    if jq -e '.problems | length > 0' <<< "$detail" >/dev/null; then
      echo "   problems: $(jq -r '.problems | join("; ")' <<< "$detail")"
    fi
    [ $SECONDS -lt $deadline ] || fail "hello $1 not deployed after ${TIMEOUT}s: deploy ${deploy//$'\t'/ }; units: $units"
    sleep 3
  done
}

deploy_created() { app_detail | jq -r '.current_deploy.created_at // "none"'; }

# --- the run -----------------------------------------------------------------

step "Sign in to $API"
email="${MERIDIAN_EMAIL:-$(cat "$SECRETS/meridian_test_email" 2>/dev/null || true)}"
password="${MERIDIAN_PASSWORD:-$(cat "$SECRETS/meridian_test_password" 2>/dev/null || true)}"
[ -n "$email" ] && [ -n "$password" ] ||
  fail "no login: set MERIDIAN_EMAIL and MERIDIAN_PASSWORD, or put them in lab/.secrets/meridian_test_email and meridian_test_password"
api POST /api/session "$(jq -nc --arg e "$email" --arg p "$password" '{email_address: $e, password: $p}')" >/dev/null

project="$(api GET /api/projects | jq -r --arg r "$REPO" '.projects[] | select(.repo_full_name == $r) | .id')"
[ -n "$project" ] || fail "no project in Meridian for $REPO"
project_detail="$(api GET "/api/projects/$project")"
branch="$(jq -r .default_branch <<< "$project_detail")"
mode="$(jq -r .deploy_mode <<< "$project_detail")"

step "Switch project $project ($REPO) from $mode to nodes"
api PUT "/api/projects/$project" "$(jq -c '{name, repo_full_name, default_branch, installation_id, config_globs, direct_commits, deploy_mode: "nodes"}' <<< "$project_detail")" >/dev/null
[ "$(api GET "/api/projects/$project" | jq -r .deploy_mode)" = nodes ] || fail "project $project is not in nodes mode"

step "Commit $CONFIG to $REPO"
# A version file left by an earlier run would make deploying v1 a no-op.
delete_file "$VERSION_FILE" "chore(hello): start the nodes e2e afresh"
put_file "$CONFIG" "$ROOT/lab/kaji/hello.yml" "chore(hello): add the nodes e2e app"
sync_project
deadline=$((SECONDS + 60))
until app="$(api GET /api/apps | jq -r --argjson p "$project" '.apps[] | select(.project.id == $p and .service == "hello" and .destination == "") | .id')" && [ -n "$app" ]; do
  [ $SECONDS -lt $deadline ] || fail "hello did not appear in Meridian 60s after the commit"
  sleep 2
  sync_project
done
kind="$(app_detail | jq -r .kind)"
[ "$kind" = image ] || fail "hello's kind is $kind, not image"
echo "   app $app"

step "Set HELLO_SECRET"
secret_id() { api GET /api/secrets | jq -r --argjson p "$project" '.projects[] | select(.id == $p) | .secrets[] | select(.name == "HELLO_SECRET") | .id'; }
first="first-$RANDOM$RANDOM"
id="$(secret_id)"
if [ -z "$id" ]; then
  api POST "/api/projects/$project/secrets" "$(jq -nc --arg v "$first" '{name: "HELLO_SECRET", value: $v}')" >/dev/null
  id="$(secret_id)"
else
  api PUT "/api/secrets/$id" "$(jq -nc --arg v "$first" '{value: $v}')" >/dev/null
fi
[ -n "$id" ] || fail "HELLO_SECRET is not listed after setting it"
stored="$(api GET /api/secrets | jq -r --argjson p "$project" '.projects[] | select(.id == $p) | .secrets[] | select(.name == "HELLO_SECRET") | .stored_in')"
[ "$stored" = meridian ] || fail "HELLO_SECRET is stored in $stored, not meridian"
! api GET /api/secrets | grep -qF "$first" || fail "the secrets list shows HELLO_SECRET's value"

for v in v1 v2; do
  step "Deploy hello $v"
  before="$(deploy_created)"
  api POST "/api/apps/$app/deploys" "$(jq -nc --arg v "$v" '{version: $v}')" >/dev/null
  sync_project
  wait_release "$v"
  wait_deployed "$v" "$before"
  expect_serving "$v $first"
done

step "Rotate HELLO_SECRET and redeploy"
second="second-$RANDOM$RANDOM"
api PUT "/api/secrets/$id" "$(jq -nc --arg v "$second" '{value: $v}')" >/dev/null
before="$(deploy_created)"
api POST "/api/apps/$app/redeploy" >/dev/null
wait_deployed v2 "$before"
expect_serving "v2 $second"

if [ "${KEEP:-}" = 1 ]; then
  mode="" # stay in nodes mode
  echo "   KEEP=1: hello stays up on ${SERVERS[*]}; project $project stays in nodes mode"
  echo "nodes e2e: ok (kept)"
  exit 0
fi

step "Remove hello from $REPO"
delete_file "$CONFIG" "chore(hello): remove the nodes e2e app"
delete_file "$VERSION_FILE" "chore(hello): remove the nodes e2e app's version"
sync_project
deadline=$((SECONDS + TIMEOUT))
n=0
while :; do
  gone_app=no reports=x containers=""
  api GET /api/apps | jq -e --argjson p "$project" 'any(.apps[]; .project.id == $p and .service == "hello")' >/dev/null || gone_app=yes
  reports="$(sqlite3 "file:$DB?mode=ro" "SELECT count(*) FROM unit_reports WHERE project_id = $project AND unit_key = 'hello'")" ||
    fail "can't read unit_reports in $DB"
  for s in "${SERVERS[@]}"; do
    containers+="$(docker exec "meridian-lab-$s-1" docker ps -aq --filter label=service=hello)"
  done
  if [ "$gone_app" = yes ] && [ "$reports" = 0 ] && [ -z "$containers" ]; then
    echo "   hello is gone from Meridian, unit_reports and both servers"
    break
  fi
  [ $SECONDS -lt $deadline ] ||
    fail "hello not removed after ${TIMEOUT}s: app gone from Meridian: $gone_app; unit_reports left: $reports; containers left: ${containers:-none}"
  n=$((n + 1))
  [ "$gone_app" = yes ] || [ $((n % 5)) -ne 0 ] || sync_project
  sleep 3
done

restore || exit 1
echo "nodes e2e: ok"
