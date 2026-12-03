#!/usr/bin/env bash
# Builds the Go server, the fake GitHub and the standalone web app, then runs
# Meridian on 127.0.0.1:3100 with an empty data directory, for the Playwright
# specs. Meridian reads GitHub with a personal token from the fake on
# 127.0.0.1:3190, which serves acme/hello: a two-file Node app with no
# Dockerfile.
#
# Meridian runs as a child, not with exec, so that both it and the fake stop
# when this script is signalled or exits.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
web="$(dirname "$here")"
repository="$(dirname "$web")"
tmp="$here/.tmp"
fake_host=127.0.0.1
fake_port=3190
token=e2e-token

mkdir -p "$tmp"
(cd "$repository/server" && go build -o "$tmp/meridian" ./cmd/meridian)
(cd "$repository/server" && go build -o "$tmp/fake-github" ./cmd/fake-github)
(cd "$web" && pnpm build:standalone)

rm -rf "$tmp/data" "$tmp/hello"
mkdir -p "$tmp/data" "$tmp/hello"
cat >"$tmp/hello/package.json" <<'EOF'
{ "name": "hello", "private": true, "scripts": { "start": "node server.js" } }
EOF
cat >"$tmp/hello/server.js" <<'EOF'
require("node:http")
  .createServer((_, res) => res.end("hello\n"))
  .listen(process.env.PORT || 8080)
EOF

fake=""
server=""
# stop ends Meridian first, which stops the web app it supervises, then the
# fake GitHub.
stop() {
  trap - EXIT INT TERM
  for pid in "$server" "$fake"; do
    if [ -n "$pid" ]; then
      kill "$pid" 2>/dev/null || true
      wait "$pid" 2>/dev/null || true
    fi
  done
}
trap stop EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

"$tmp/fake-github" -addr "$fake_host:$fake_port" -repo "acme/hello=$tmp/hello" -token "$token" &
fake=$!
# Wait for the fake to listen, so Meridian's first read finds it.
listening=""
for _ in $(seq 100); do
  if (exec 3<>"/dev/tcp/$fake_host/$fake_port") 2>/dev/null; then
    listening=1
    break
  fi
  if ! kill -0 "$fake" 2>/dev/null; then
    echo "serve.sh: fake-github didn't start" >&2
    exit 1
  fi
  sleep 0.1
done
if [ -z "$listening" ]; then
  echo "serve.sh: fake-github isn't listening on $fake_host:$fake_port" >&2
  exit 1
fi

export MERIDIAN_DATA_DIR="$tmp/data"
export SECRET_KEY_BASE=e2e-secret
# 32 zero bytes: the vault seals the services' variables.
export MERIDIAN_SECRETS_KEY=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
export MERIDIAN_URL=http://127.0.0.1:3100
export PORT=3100
export MERIDIAN_WEB_DIR="$web/.next/standalone"
export GITHUB_API_URL="http://$fake_host:$fake_port/"
export GITHUB_TOKEN="$token"
"$tmp/meridian" &
server=$!
wait "$server"
