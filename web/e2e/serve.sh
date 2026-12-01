#!/usr/bin/env bash
# Builds the Go server and the standalone web app, then runs Meridian on
# 127.0.0.1:3100 with an empty data directory, for the Playwright specs.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
web="$(dirname "$here")"
tmp="$here/.tmp"

mkdir -p "$tmp"
(cd "$web/../server" && go build -o "$tmp/meridian" ./cmd/meridian)
(cd "$web" && pnpm build:standalone)

rm -rf "$tmp/data"
mkdir -p "$tmp/data"

export MERIDIAN_DATA_DIR="$tmp/data"
export SECRET_KEY_BASE=e2e-secret
export MERIDIAN_URL=http://127.0.0.1:3100
export HTTP_PORT=3100
export MERIDIAN_WEB_DIR="$web/.next/standalone"
exec "$tmp/meridian"
