#!/usr/bin/env bash
# Builds Dockerfile.next and checks that the image serves Meridian, keeps the
# web server apart from the data and the secrets, and stops cleanly.
set -euo pipefail

name=meridian-next-smoke

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }

docker build -f Dockerfile.next -t meridian-next .
docker rm -f "$name" >/dev/null 2>&1 || true
docker volume rm "$name" >/dev/null 2>&1 || true
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; docker volume rm "$name" >/dev/null 2>&1 || true' EXIT
docker run -d --name "$name" -p 127.0.0.1:3900:80 -v "$name":/rails/storage \
  -e SECRET_KEY_BASE=smoke-secret -e MERIDIAN_URL=http://localhost:3900 meridian-next >/dev/null

for _ in $(seq 1 60); do curl -fsS http://localhost:3900/up >/dev/null 2>&1 && break; sleep 1; done
curl -fsS http://localhost:3900/up >/dev/null
ok "/up answers"
test "$(curl -s -o /dev/null -w '%{http_code}' http://localhost:3900/first_run)" = 200 || fail "/first_run is not 200"
ok "/first_run is 200"
# Not piped straight into grep -q: with pipefail, docker logs dying of SIGPIPE
# would fail the check.
grep -q "Meridian setup code: " <<<"$(docker logs "$name" 2>&1)" || fail "no setup code in the logs"
ok "the setup code is logged"
test "$(docker exec "$name" stat -c %a /rails/storage)" = 700 || fail "/rails/storage is not 700"
ok "/rails/storage is 700"

# The web server runs as its own user and cannot read the database or
# Meridian's environment. Check by UID, not by name: Next.js renames its
# process, and procps shortens user names over 8 characters. The kernel
# records the UID that opened the socket listening on 127.0.0.1:3001 (0BB9).
listen_uid="$(docker exec "$name" awk '$2 == "0100007F:0BB9" && $4 == "0A" { print $8 }' /proc/net/tcp)"
test "$listen_uid" = 1002 || fail "the socket on 127.0.0.1:3001 belongs to UID '$listen_uid', not 1002"
# And what sudo runs, the only process under it, is that user too.
child_uids="$(docker exec "$name" sh -c 'ps -o uid= --ppid "$(pgrep -x sudo)"' | tr -d ' ')"
test "$child_uids" = 1002 || fail "sudo's children run as UID '$child_uids', not 1002"
ok "the web server runs as UID 1002 (meridian-web)"
if docker exec -u meridian-web "$name" cat /rails/storage/production.sqlite3 >/dev/null 2>&1; then
  fail "meridian-web can read the database"
fi
ok "meridian-web cannot read the database"
if docker exec -u meridian-web "$name" cat /proc/1/environ >/dev/null 2>&1; then
  fail "meridian-web can read Meridian's environment"
fi
ok "meridian-web cannot read Meridian's environment"

# The server stops the web server by closing its stdin, through sudo. A clean
# stop finishes well inside Docker's timeout, with status 0; a SIGKILL after
# the timeout would show as 137.
start=$(date +%s)
docker stop -t 20 "$name" >/dev/null
took=$(( $(date +%s) - start ))
test "$took" -lt 15 || fail "docker stop took ${took}s"
code="$(docker inspect -f '{{.State.ExitCode}}' "$name")"
test "$code" = 0 || fail "the container exited with $code"
logs="$(docker logs "$name" 2>&1)"
grep -q 'msg="shutting down"' <<<"$logs" || fail "no shutdown in the logs"
if grep -q "didn't stop within" <<<"$logs"; then fail "the web server ignored its closed stdin"; fi
ok "docker stop took ${took}s, exit code 0, clean shutdown"
echo "smoke-next: all checks passed"
