#!/usr/bin/env bash
# Builds the Go server and the standalone web app, then runs Meridian on
# 127.0.0.1:3100 with an empty data directory, for the Playwright specs.
#
# Meridian runs as a child, not with exec, so that it stops when this script
# is signalled or exits.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
web="$(dirname "$here")"
repository="$(dirname "$web")"
tmp="$here/.tmp"

mkdir -p "$tmp"
(cd "$repository/server" && go build -o "$tmp/meridian" ./cmd/meridian)
(cd "$web" && pnpm build:standalone)

rm -rf "$tmp/data"
mkdir -p "$tmp/data"

server=""
# stop ends Meridian, which stops the web app it supervises.
stop() {
  trap - EXIT INT TERM
  if [ -n "$server" ]; then
    kill "$server" 2>/dev/null || true
    wait "$server" 2>/dev/null || true
  fi
}
trap stop EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

export MERIDIAN_DATA_DIR="$tmp/data"
export SECRET_KEY_BASE=e2e-secret
export MERIDIAN_URL=http://127.0.0.1:3100
export PORT=3100
export MERIDIAN_WEB_DIR="$web/.next/standalone"
"$tmp/meridian" &
server=$!
wait "$server"
