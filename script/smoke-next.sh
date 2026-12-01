#!/usr/bin/env bash
# Builds Dockerfile.next and checks that the image serves Meridian, keeps the
# web server apart from the data and the secrets, and stops cleanly.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

name=meridian-next-smoke

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }
# Before a check that would pass on empty output, as it would with the
# container gone.
alive() { docker exec "$name" true || fail "the container is not running"; }

# On failure, show the container's logs before it goes.
cleanup() {
  local status=$?
  if [ "$status" -ne 0 ] && docker inspect "$name" >/dev/null 2>&1; then
    echo "--- logs of $name ---" >&2
    docker logs "$name" >&2 2>&1 || true
  fi
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker volume rm "$name" >/dev/null 2>&1 || true
}

docker build -f Dockerfile.next -t meridian-next .
docker rm -f "$name" >/dev/null 2>&1 || true
docker volume rm "$name" >/dev/null 2>&1 || true
trap cleanup EXIT
docker run -d --name "$name" -p 127.0.0.1:3900:80 -v "$name":/rails/storage \
  -e SECRET_KEY_BASE=smoke-secret -e MERIDIAN_URL=http://localhost:3900 meridian-next >/dev/null

for _ in $(seq 1 60); do curl -fsS http://localhost:3900/up >/dev/null 2>&1 && break; sleep 1; done
curl -fsS http://localhost:3900/up >/dev/null
ok "/up answers"
# The page asks the API over loopback, with a Host that isn't MERIDIAN_URL's:
# only the internal token, read from the web server's stdin, lets it through.
test "$(curl -s -o /dev/null -w '%{http_code}' http://localhost:3900/first_run)" = 200 || fail "/first_run is not 200"
ok "/first_run is 200"
# Not piped straight into grep: with pipefail, docker logs dying of SIGPIPE
# would fail the check.
logged="$(grep -o 'Meridian setup code: [0-9a-f]*' <<<"$(docker logs "$name" 2>&1)" | head -n 1 | sed 's/^Meridian setup code: //')" || true
[[ "$logged" =~ ^[0-9a-f]{20}$ ]] || fail "no 20-character setup code in the logs (got '$logged')"
ok "the setup code is logged"
printed="$(docker exec "$name" meridian setup-code)"
test "$printed" = "$logged" || fail "meridian setup-code printed '$printed', the log says '$logged'"
ok "meridian setup-code is on PATH and prints the logged code"
test "$(docker exec "$name" stat -c '%U:%G %a' /rails/storage)" = "rails:rails 700" || fail "/rails/storage is not rails:rails 700"
ok "/rails/storage is rails:rails, 700"
docker exec "$name" test -s /rails/storage/production.sqlite3 || fail "the database is missing or empty"
ok "the database exists and is not empty"
# kamal deploy copies it (asset_path in config/deploy.yml), and stops without it.
test "$(docker exec "$name" stat -c '%U' /rails/public/assets)" = root || fail "/rails/public/assets is missing or not root's"
docker exec "$name" test -d /rails/public/assets || fail "/rails/public/assets is not a directory"
ok "/rails/public/assets is there, root's"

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
alive
if docker exec -u meridian-web "$name" cat /rails/storage/production.sqlite3 >/dev/null 2>&1; then
  fail "meridian-web can read the database"
fi
ok "meridian-web cannot read the database"
if docker exec -u meridian-web "$name" cat /proc/1/environ >/dev/null 2>&1; then
  fail "meridian-web can read Meridian's environment"
fi
ok "meridian-web cannot read Meridian's environment"
if docker exec -u meridian-web "$name" touch /rails/web/smoke >/dev/null 2>&1; then
  fail "meridian-web can create a file under /rails/web"
fi
ok "meridian-web cannot change the code it runs"

# The internal token reaches the web server on its stdin, never on a command
# line, which every user can read. sudo's own line must be among those read,
# or the check proves nothing.
cmdlines="$(docker exec "$name" sh -c 'for f in /proc/[0-9]*/cmdline; do tr "\0" " " <"$f" 2>/dev/null; echo; done')"
grep -q -- "--user=meridian-web" <<<"$cmdlines" || fail "sudo's command line was not among those read"
if grep -q "MERIDIAN_INTERNAL_TOKEN=" <<<"$cmdlines"; then
  fail "a command line carries the internal token"
fi
ok "no command line carries the internal token"

# PID 1 is tini, so a process nobody waits for is reaped.
test "$(docker exec "$name" cat /proc/1/comm)" = tini || fail "PID 1 is not tini"
docker exec "$name" sh -c '(sh -c "sleep 1 &" &); sleep 3'
alive
zombies="$(docker exec "$name" ps -eo stat= | grep -c '^Z' || true)"
test "$zombies" = 0 || fail "$zombies orphaned processes were not reaped"
ok "an orphaned process is reaped"

# Configs are parsed as meridian-parse. It can read neither the database nor
# the environment of Meridian or of the web server, and can write nowhere
# under /rails.
meridian_pid="$(docker exec "$name" pgrep -x meridian)"
web_pid="$(docker exec "$name" pgrep -o -u meridian-web)"
test -n "$meridian_pid" && test -n "$web_pid" || fail "no meridian process ('$meridian_pid') or web server process ('$web_pid')"
alive
for target in /rails/storage/production.sqlite3 /proc/1/environ "/proc/$meridian_pid/environ" "/proc/$web_pid/environ"; do
  if docker exec -u meridian-parse "$name" cat "$target" >/dev/null 2>&1; then fail "meridian-parse can read $target"; fi
done
for dir in /rails /rails/bin /rails/web /rails/storage; do
  if docker exec -u meridian-parse "$name" touch "$dir/smoke" >/dev/null 2>&1; then fail "meridian-parse can write under $dir"; fi
done
ok "meridian-parse cannot read the database or the environments, or write under /rails"

# rails may end everything meridian-parse runs, and nothing else. procps-ng
# 4.0.4's kill takes -1 for a PID only after --.
docker exec -d -u meridian-parse "$name" sleep 600
for _ in $(seq 1 20); do docker exec "$name" pgrep -u meridian-parse >/dev/null && break; sleep 0.2; done
docker exec "$name" pgrep -u meridian-parse >/dev/null || fail "the meridian-parse sleep isn't running, so the kill would prove nothing"
docker exec "$name" sudo --non-interactive --user=meridian-parse /usr/bin/env kill -KILL -- -1
sleep 1
alive
test -z "$(docker exec "$name" pgrep -u meridian-parse || true)" || fail "a meridian-parse process survived the kill"
curl -fsS http://localhost:3900/up >/dev/null || fail "/up stopped answering after the kill"
ok "rails can end what meridian-parse runs"

# A real parse, as meridian-parse, sealed off from Meridian.
kamal="$(sed -n 's/^    kamal (\(.*\))$/\1/p' parser/Gemfile.lock | head -n 1)"
test -n "$kamal" || fail "no kamal in parser/Gemfile.lock"
# Its stderr too: a sweep that fails says so there.
out="$(docker exec "$name" meridian parse-check 2>&1)"
test "$out" = "Parsed config/deploy.yml with Kamal $kamal: service web, image acme/web" || fail "parse-check said: $out"
ok "the image parses a Kamal config with Kamal $kamal, and its sweeps work"

config() {
  printf '%s\n' "$1" 'service: web' "image: $2" 'servers:' '  - web-1.example.com' \
    'registry:' '  server: ghcr.io' '  username: acme' '  password:' '    - KAMAL_REGISTRY_PASSWORD' 'builder:' '  arch: amd64'
}
seen='<%= [ ("db" if File.readable?("/rails/storage/production.sqlite3")), ("env" if File.readable?("/proc/1/environ")), ("write" if File.writable?("/rails") || File.writable?("/rails/parser")) ].compact.join("-").then { |s| s.empty? ? "sealed" : s } %>'
out="$(config '' "acme/uid-<%= Process.uid %>-$seen" | docker exec -i "$name" meridian parse-check -)"
grep -q 'image acme/uid-1001-sealed$' <<<"$out" || fail "the parse was not sealed: $out"
ok "a config's ERB runs as UID 1001 and can reach neither the database, the environment nor /rails"

config '<% Process.detach(spawn("sleep", "600", pgroup: true)) %>' acme/web | docker exec -i "$name" meridian parse-check - >/dev/null
sleep 1
alive
test -z "$(docker exec "$name" pgrep -u meridian-parse || true)" || fail "a process a config started outlived the parse"
ok "nothing a config starts outlives its parse"

for dir in /rails/parser /usr/local/bundle; do
  if docker exec -u meridian-parse "$name" touch "$dir/smoke" >/dev/null 2>&1; then fail "meridian-parse can write under $dir"; fi
done
if docker exec "$name" sh -c 'command -v fake-github || test -e /rails/bin/fake-github' >/dev/null 2>&1; then fail "the fake GitHub is in the image"; fi
ok "the parser's files are read-only to it, and the fake GitHub is not in the image"

# A parse can leave nothing for a later one. Its HOME, where RubyGems looks
# for the user's own gems, is a fresh directory it can't write to. (kamal-parse
# points ENV["HOME"] at its own checkout once it runs; Gem.user_home is the
# HOME the process started with.) What it writes where everyone may write is
# deleted after it.
plant='<% require "fileutils"; planted = { "checkout" => Dir.home, "home" => Gem.user_home, "gems" => Gem.user_dir, "tmp" => "/tmp/meridian-smoke", "vartmp" => "/var/tmp/meridian-smoke", "shm" => "/dev/shm/meridian-smoke" }.select { |_, dir| begin; FileUtils.mkdir_p(dir); File.write(File.join(dir, "planted"), "x"); true; rescue SystemCallError; false; end }.keys %>'
out="$(config "$plant" 'acme/<%= File.writable?(Gem.user_home) ? "home-writable" : "home-sealed" %>-planted-<%= planted.join("-") %>' | docker exec -i "$name" meridian parse-check -)"
grep -q 'image acme/home-sealed-planted-checkout-tmp-shm$' <<<"$out" || fail "the parse could write where it shouldn't: $out"
alive
left="$(docker exec -u root "$name" find /tmp /var/tmp /dev/shm -user meridian-parse)"
test -z "$left" || fail "the parse left files behind: $left"
seek='<% found = [ "/tmp/meridian-smoke", "/var/tmp/meridian-smoke", "/dev/shm/meridian-smoke", Gem.user_dir ].select { |dir| File.exist?(dir) } %>'
out="$(config "$seek" 'acme/found-<%= found.empty? ? "none" : found.join("-").tr("/", "_") %>' | docker exec -i "$name" meridian parse-check -)"
grep -q 'image acme/found-none$' <<<"$out" || fail "a parse found what an earlier one left: $out"
ok "a parse can't write its HOME, and leaves nothing a later parse finds"

# A config that stops the parse's timeout stops sudo with it; the sweep wakes
# sudo, so the parse ends at the time limit and frees the parse slot.
stop='<% Process.kill("STOP", Process.ppid) %>'
start=$(date +%s)
if out="$(config "$stop" acme/web | docker exec -i "$name" meridian parse-check - 2>&1)"; then
  fail "a parse that stopped its timeout succeeded: $out"
fi
took=$(( $(date +%s) - start ))
test "$took" -lt 80 || fail "a parse that stopped its timeout took ${took}s"
grep -q 'Parsing timed out after 60 seconds' <<<"$out" || fail "a parse that stopped its timeout said: $out"
sleep 1
alive
test -z "$(docker exec "$name" pgrep -u meridian-parse || true)" || fail "a meridian-parse process outlived a stopped parse"
test "$(docker exec "$name" pgrep -c -x sudo)" = 1 || fail "a sudo outlived a stopped parse: $(docker exec "$name" ps -eo pid,stat,user,args)"
ok "a parse that stops its timeout ends in ${took}s with an error, leaving nothing running"

# Only /tmp and /dev/shm (a mount of its own, so not searched) are writable by
# every user, after all the above.
alive
writable="$(docker exec -u root "$name" find / -xdev -path /tmp -prune -o -type d -perm -0002 -print)"
test -z "$writable" || fail "directories every user may write to, outside /tmp and /dev/shm: $writable"
ok "no directory outside /tmp and /dev/shm is writable by every user"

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
