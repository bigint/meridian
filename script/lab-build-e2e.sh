#!/usr/bin/env bash
# Builds hello from source and deploys it to every node, end to end: a push to
# the test infra repository, a build on the build server over SSH, a push to
# the lab registry, a deploy by kaji node on every node, and Torii serving it.
# Meridian's HTTP API drives Meridian, gh the repository, and docker exec
# looks at what the lab servers serve.
#
# It switches the test project to nodes, sets REGISTRY_PASSWORD, commits
# lab/kaji/hello/Dockerfile to the repository's root and lab/kaji/hello-build.yml
# as deploy/hello.yml (hosts "*", image in registry:5000), and turns Build on
# push and Deploy on push on. Then:
#
#   1. The head commit's build is pushed, and every node runs and serves it.
#   2. A change is pushed, built and deployed, so there is a release to roll
#      back from.
#   3. Roll back: every node runs the version before, and Deploy on push is off.
#   4. A change is pushed: it is built and pushed, and nothing redeploys.
#   5. hello is removed from the repository and from every node.
#
# On every exit the project goes back to the deploy mode it had. It stops at
# the first failed check.
#
# Before it: bin/dev (with GITHUB_TOKEN), bin/lab up, bin/lab agents,
# bin/lab nodes and bin/lab build-server. Prints "build e2e: ok" at the end.
#
# KEEP=1 stops after step 4 and leaves hello running on every node, with the
# project in nodes mode, to look at in Meridian.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SECRETS="$ROOT/lab/.secrets"
REPO="${LAB_REPO:-bigint/meridian-infra-test}"
CONFIG=deploy/hello.yml
VERSION_FILE=deploy/hello.version
CHANGE_FILE=build-e2e.txt
# Every lab server but the build server, aps2-az1-node-02: bin/lab build-server
# gives them the node role.
NODES=(aps2-az1-node-01 apse1-az1-node-01 use1-az1-node-01 euc1-az1-node-01 apse2-az1-node-01)
TIMEOUT="${TIMEOUT:-300}"

fail() { echo "build e2e: FAIL: $*" >&2; exit 1; }
step() { echo "== $*"; }
for tool in curl jq gh docker base64; do
  command -v "$tool" >/dev/null || fail "$tool is not installed"
done

# --- Meridian's API ----------------------------------------------------------

# shellcheck source=lab/api.sh
. "$ROOT/lab/api.sh"
api_fail() { fail "$*"; }

# Set once the project's mode is known: what restore puts back.
project="" mode="" project_detail=""

# restore puts the project back in the mode it started in, when it was
# switched. It runs on every exit too, so a failed check never leaves the
# project in nodes mode; it returns 1 when Meridian refuses.
restore() {
  [ -n "$mode" ] && [ "$mode" != nodes ] || return 0
  local status
  status="$(api_call PUT "/api/projects/$project" "$(jq -c --arg m "$mode" \
    '{name, repo_full_name, default_branch, installation_id, config_globs, direct_commits, deploy_mode: $m}' <<< "$project_detail")")"
  if [ "$status" = 200 ]; then
    echo "== Put project $project back in $mode mode"
  else
    echo "build e2e: WARNING: could not put project $project back in $mode mode (HTTP $status); do it in its settings" >&2
    mode=""
    return 1
  fi
  mode=""
}
cleanup() {
  local rc=$?
  restore || true
  api_cleanup
  exit "$rc"
}
trap cleanup EXIT

sync_project() { api POST "/api/projects/$project/sync" >/dev/null; }

app_detail() { api GET "/api/apps/$app"; }

# --- the infra repository ----------------------------------------------------

# The file's blob SHA, or nothing when it isn't there.
file_sha() {
  local out
  out="$(gh api "repos/$REPO/contents/$1?ref=$branch" --jq .sha 2>/dev/null)" || return 0
  echo "$out"
}

# The file's text on the branch, or nothing when it isn't there.
file_text() {
  gh api "repos/$REPO/contents/$1?ref=$branch" --jq .content 2>/dev/null | base64 --decode 2>/dev/null || true
}

put_file() { # PATH LOCAL_FILE MESSAGE; the new commit's SHA on stdout
  local sha
  sha="$(file_sha "$1")"
  gh api -X PUT "repos/$REPO/contents/$1" -f message="$3" -f branch="$branch" \
    -f content="$(base64 < "$2" | tr -d '\n')" ${sha:+-f sha="$sha"} --jq .commit.sha ||
    fail "can't write $1 in $REPO"
}

delete_file() { # PATH MESSAGE; nothing when it isn't there
  local sha
  sha="$(file_sha "$1")"
  [ -n "$sha" ] || return 0
  gh api -X DELETE "repos/$REPO/contents/$1" -f message="$2" -f branch="$branch" -f sha="$sha" \
    --jq .commit.sha >/dev/null || fail "can't delete $1 in $REPO"
}

# push_change MESSAGE: a commit that changes only CHANGE_FILE; its SHA.
push_change() {
  local file
  file="$(mktemp)"
  echo "build e2e change $RANDOM$RANDOM" > "$file"
  put_file "$CHANGE_FILE" "$file" "$1"
  rm -f "$file"
}

# --- the lab servers ---------------------------------------------------------

# GET / for hello.lab through a server's Torii: "<status> <body>".
serve() {
  docker exec "meridian-lab-$1-1" sh -c \
    'b="$(curl -s --max-time 5 -o /tmp/hello-body -w "%{http_code}" -H "Host: hello.lab" "http://$(hostname)/")"; echo "$b $(cat /tmp/hello-body 2>/dev/null)"; rm -f /tmp/hello-body'
}

expect_serving() {
  local s got
  for s in "${NODES[@]}"; do
    got="$(serve "$s")"
    [ "${got%% *}" = 200 ] || fail "$s answers \"$got\" for hello.lab, not 200"
  done
  echo "   every node answers 200 for hello.lab"
}

# --- waiting -----------------------------------------------------------------

# wait_build SHA: until the app's build of commit SHA is pushed; its tag on
# stdout. A failed or cancelled build fails, with the end of its log.
wait_build() {
  local deadline=$((SECONDS + TIMEOUT)) n=0 build status waiting=""
  while :; do
    build="$(app_detail | jq -c --arg c "$1" 'first(.builds[] | select(.commit_sha == $c)) // empty')"
    [ -n "$build" ] || build='{}'
    status="$(jq -r '.status // "none"' <<< "$build")"
    case "$status" in
      pushed)
        jq -r .tag <<< "$build"
        return
        ;;
      failed | cancelled)
        echo "   the end of build $(jq -r .id <<< "$build")'s log:" >&2
        api GET "/api/builds/$(jq -r .id <<< "$build")/log" | tail -n 20 | sed 's/^/     /' >&2
        fail "the build of ${1:0:7} is $status: $(jq -r '.error // ""' <<< "$build")"
        ;;
      queued)
        local why
        why="$(jq -r '.error // ""' <<< "$build")"
        if [ -n "$why" ] && [ "$why" != "$waiting" ]; then
          echo "   build of ${1:0:7} waits: $why" >&2
          waiting="$why"
        fi
        ;;
    esac
    [ $SECONDS -lt $deadline ] || fail "the build of ${1:0:7} is ${status} after ${TIMEOUT}s; problems: $(app_detail | jq -r '.problems | join("; ")')"
    n=$((n + 1))
    # The build is queued by a sync's poll of the source repo.
    [ "$status" != none ] || [ $((n % 5)) -ne 0 ] || sync_project
    sleep 3
  done
}

# wait_nodes [VERSION]: until every node reports succeeded at one version,
# the version of the app's newest release, and that is VERSION when given.
# The version on stdout. Without VERSION it must be the tag of a pushed
# build: Meridian's deploy commits are commits to the source repo too, and
# with Deploy on push on they are built and deployed in turn.
wait_nodes() {
  local deadline=$((SECONDS + TIMEOUT)) n=0 detail release units
  while :; do
    detail="$(app_detail)"
    release="$(jq -r '.releases[0].version // ""' <<< "$detail")"
    units="$(jq -r '[.units[] | "\(.server)=\(.status)@\(.version // "-")"] | sort | join(" ")' <<< "$detail")"
    if jq -e '[.units[] | select(.status == "failed")] | length > 0' <<< "$detail" >/dev/null; then
      fail "a node failed hello: $(jq -r '[.units[] | select(.status == "failed") | "\(.server): \(.error // "")"] | join("; ")' <<< "$detail")"
    fi
    if [ -n "$release" ] && { [ -z "${1:-}" ] || [ "$release" = "$1" ]; } &&
      jq -e --arg v "$release" --args '
        ($ARGS.positional - [.units[].server]) == [] and
        all(.units[]; .status == "succeeded" and .version == $v) and
        any(.builds[]; .tag == $v and .status == "pushed")' "${NODES[@]}" <<< "$detail" >/dev/null; then
      echo "   $units" >&2
      echo "$release"
      return
    fi
    if jq -e '.problems | length > 0' <<< "$detail" >/dev/null; then
      echo "   problems: $(jq -r '.problems | join("; ")' <<< "$detail")" >&2
    fi
    [ $SECONDS -lt $deadline ] || fail "the nodes don't all run ${1:-the newest release ($release)} after ${TIMEOUT}s: $units"
    n=$((n + 1))
    [ $((n % 5)) -ne 0 ] || sync_project
    sleep 3
  done
}

# --- the run -----------------------------------------------------------------

step "Sign in to $API"
api_sign_in

project="$(api GET /api/projects | jq -r --arg r "$REPO" '.projects[] | select(.repo_full_name == $r) | .id')"
[ -n "$project" ] || fail "no project in Meridian for $REPO"
project_detail="$(api GET "/api/projects/$project")"
branch="$(jq -r .default_branch <<< "$project_detail")"
mode="$(jq -r .deploy_mode <<< "$project_detail")"

step "Switch project $project ($REPO) from $mode to nodes"
api PUT "/api/projects/$project" "$(jq -c '{name, repo_full_name, default_branch, installation_id, config_globs, direct_commits, deploy_mode: "nodes"}' <<< "$project_detail")" >/dev/null
[ "$(api GET "/api/projects/$project" | jq -r .deploy_mode)" = nodes ] || fail "project $project is not in nodes mode"

step "Set REGISTRY_PASSWORD, the lab registry's"
[ -s "$SECRETS/registry_password" ] || fail "no lab/.secrets/registry_password: run bin/lab up first"
registry_password="$(cat "$SECRETS/registry_password")"
secret_id() { api GET /api/secrets | jq -r --argjson p "$project" '.projects[] | select(.id == $p) | .secrets[] | select(.name == "REGISTRY_PASSWORD") | .id'; }
id="$(secret_id)"
if [ -z "$id" ]; then
  api POST "/api/projects/$project/secrets" "$(jq -nc --arg v "$registry_password" '{name: "REGISTRY_PASSWORD", value: $v}')" >/dev/null
  id="$(secret_id)"
else
  api PUT "/api/secrets/$id" "$(jq -nc --arg v "$registry_password" '{value: $v}')" >/dev/null
fi
[ -n "$id" ] || fail "REGISTRY_PASSWORD is not listed after setting it"

step "Commit the Dockerfile and $CONFIG to $REPO"
# A version file left by an earlier run would deploy that run's tag.
delete_file "$VERSION_FILE" "chore(hello): start the build e2e afresh"
put_file Dockerfile "$ROOT/lab/kaji/hello/Dockerfile" "chore(hello): the build e2e's Dockerfile" >/dev/null
config="$(mktemp)"
sed "s#meridian.source: .*#meridian.source: $REPO#" "$ROOT/lab/kaji/hello-build.yml" > "$config"
put_file "$CONFIG" "$config" "chore(hello): add the build e2e app" >/dev/null
rm -f "$config"
sync_project
deadline=$((SECONDS + 60))
until app="$(api GET /api/apps | jq -r --argjson p "$project" '.apps[] | select(.project.id == $p and .service == "hello" and .destination == "") | .id')" && [ -n "$app" ]; do
  [ $SECONDS -lt $deadline ] || fail "hello did not appear in Meridian 60s after the commit"
  sleep 2
  sync_project
done
deadline=$((SECONDS + 60))
until [ "$(app_detail | jq -r '.source_repo // ""')" = "$REPO" ]; do
  [ $SECONDS -lt $deadline ] || fail "hello's source repo is not $REPO 60s after the commit"
  sleep 2
  sync_project
done
echo "   app $app"

step "Turn Build on push and Deploy on push on"
api PUT "/api/apps/$app/build-settings" '{"build_on_push": true, "deploy_on_push": true}' >/dev/null
app_detail | jq -e '.build_on_push and .deploy_on_push' >/dev/null || fail "hello's switches are not both on"

step "Build the head commit and deploy it to every node"
head="$(gh api "repos/$REPO/commits/$branch" --jq .sha)" || fail "can't read the head of $REPO"
sync_project
tag="$(wait_build "$head")"
echo "   build of ${head:0:7}: pushed $tag"
running="$(wait_nodes)"
[ "$running" = "$tag" ] || echo "   the nodes run $running, built from a later commit (Meridian's deploy commits are pushes too)"
expect_serving

step "Push a change and deploy it"
head="$(push_change "chore(hello): a change for the build e2e")"
sync_project
tag="$(wait_build "$head")"
echo "   build of ${head:0:7}: pushed $tag"
wait_nodes >/dev/null
expect_serving

step "Roll back"
# Retried: a deploy commit landing meanwhile makes Git move under the roll back.
tries=0
while :; do
  detail="$(app_detail)"
  release="$(jq -r '.releases[0].id' <<< "$detail")"
  status="$(api_call POST "/api/apps/$app/rollbacks" "$(jq -nc --argjson r "$release" '{release_id: $r}')")"
  case "$status" in
    2??) break ;;
    000) fail "POST /api/apps/$app/rollbacks: can't reach Meridian at $API" ;;
    409 | 422)
      tries=$((tries + 1))
      [ $tries -lt 10 ] || fail "roll back refused $tries times: $(api_error)"
      echo "   roll back refused ($status: $(api_error)); trying again after a sync"
      sync_project
      sleep 5
      ;;
    *) fail "POST /api/apps/$app/rollbacks answered $status: $(api_error)" ;;
  esac
done
previous="$(file_text "$VERSION_FILE" | tr -d '[:space:]')"
[ -n "$previous" ] || fail "$VERSION_FILE is empty after the roll back"
echo "   rolled back to $previous"
app_detail | jq -e '(.deploy_on_push | not) and .deploy_paused_by_rollback' >/dev/null ||
  fail "Deploy on push is not paused by the roll back"
sync_project
wait_nodes "$previous" >/dev/null
expect_serving
rolled_back_at="$(app_detail | jq -r '.current_deploy.created_at // "none"')"

step "Push a change: it builds, and nothing redeploys"
head="$(push_change "chore(hello): a change after the roll back")"
sync_project
tag="$(wait_build "$head")"
echo "   build of ${head:0:7}: pushed $tag"
# Long enough for a deploy, had one been asked for, to reach Git and the nodes.
sleep 15
sync_project
sleep 5
version="$(file_text "$VERSION_FILE" | tr -d '[:space:]')"
[ "$version" = "$previous" ] || fail "$VERSION_FILE moved from $previous to $version after the roll back"
detail="$(app_detail)"
[ "$(jq -r '.current_deploy.created_at // "none"' <<< "$detail")" = "$rolled_back_at" ] ||
  fail "a deploy was recorded after the roll back: $(jq -c '.current_deploy | {kind, version, requested_by}' <<< "$detail")"
jq -e '.deploy_on_push | not' <<< "$detail" >/dev/null || fail "Deploy on push came back on"
wait_nodes "$previous" >/dev/null
expect_serving
echo "   $tag is pushed; every node still runs $previous"

if [ "${KEEP:-}" = 1 ]; then
  mode="" # stay in nodes mode
  echo "   KEEP=1: hello stays up on ${NODES[*]}; project $project stays in nodes mode"
  echo "build e2e: ok (kept)"
  exit 0
fi

step "Remove hello from $REPO"
api PUT "/api/apps/$app/build-settings" '{"build_on_push": false}' >/dev/null
delete_file "$CONFIG" "chore(hello): remove the build e2e app"
delete_file "$VERSION_FILE" "chore(hello): remove the build e2e app's version"
delete_file Dockerfile "chore(hello): remove the build e2e's Dockerfile"
delete_file "$CHANGE_FILE" "chore(hello): remove the build e2e's change file"
sync_project
deadline=$((SECONDS + TIMEOUT))
n=0
while :; do
  gone_app=no containers=""
  api GET /api/apps | jq -e --argjson p "$project" 'any(.apps[]; .project.id == $p and .service == "hello")' >/dev/null || gone_app=yes
  for s in "${NODES[@]}"; do
    containers+="$(docker exec "meridian-lab-$s-1" docker ps -aq --filter label=service=hello)"
  done
  if [ "$gone_app" = yes ] && [ -z "$containers" ]; then
    echo "   hello is gone from Meridian and every node"
    break
  fi
  [ $SECONDS -lt $deadline ] ||
    fail "hello not removed after ${TIMEOUT}s: app gone from Meridian: $gone_app; containers left: ${containers:-none}"
  n=$((n + 1))
  [ "$gone_app" = yes ] || [ $((n % 5)) -ne 0 ] || sync_project
  sleep 3
done

restore || exit 1
echo "build e2e: ok"
