#!/usr/bin/env bash
# Builds the Go server, the fake GitHub and the standalone web app, then runs
# Meridian on 127.0.0.1:3100 with an empty data directory, for the Playwright
# specs. Meridian reads GitHub from the fake on 127.0.0.1:3190, which serves
# server/testdata/infra as example/infra, and parses configs with the real
# parser: ruby must be on PATH and parser/'s gems installed.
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

# Under bin/ci this script inherits the Rails app's Bundler environment:
# RUBYOPT preloads the Rails bundle, BUNDLE_GEMFILE and BUNDLE_LOCKFILE name
# the Rails app's files (so bundle check in parser/ would check, and rewrite,
# the Rails Gemfile.lock), and GEM_HOME and GEM_PATH point at the Rails bundle,
# hiding the parser's gems from the parse. Drop all of it, for bundle check and
# for Meridian alike, putting GEM_HOME and GEM_PATH back as they were before
# Bundler changed them.
unset RUBYOPT RUBYLIB BUNDLE_GEMFILE BUNDLE_LOCKFILE BUNDLE_BIN_PATH \
  BUNDLER_SETUP BUNDLER_VERSION
for name in GEM_HOME GEM_PATH; do
  original="BUNDLER_ORIG_$name"
  if [ -z "${!original+set}" ]; then
    continue
  elif [ "${!original}" = BUNDLER_ENVIRONMENT_PRESERVER_INTENTIONALLY_NIL ]; then
    unset "$name"
  else
    export "$name=${!original}"
  fi
done

if ! command -v ruby >/dev/null; then
  echo "serve.sh: ruby isn't on PATH (export PATH=\"/opt/homebrew/bin:\$PATH\")" >&2
  exit 1
fi
if ! (cd "$repository/parser" && bundle check >/dev/null); then
  echo "serve.sh: parser/'s gems aren't installed (cd parser && bundle install)" >&2
  exit 1
fi

mkdir -p "$tmp"
(cd "$repository/server" && go build -o "$tmp/meridian" ./cmd/meridian)
(cd "$repository/server" && go build -o "$tmp/fake-github" ./cmd/fake-github)
(cd "$web" && pnpm build:standalone)

rm -rf "$tmp/data"
mkdir -p "$tmp/data"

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

"$tmp/fake-github" -addr "$fake_host:$fake_port" \
  -repo "example/infra=$repository/server/testdata/infra" \
  -token "$token" &
fake=$!

# Wait for the fake to listen, so Meridian's first sync finds it.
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
export MERIDIAN_URL=http://127.0.0.1:3100
export HTTP_PORT=3100
export MERIDIAN_WEB_DIR="$web/.next/standalone"
export MERIDIAN_PARSER_DIR="$repository/parser"
export GITHUB_API_URL="http://$fake_host:$fake_port/"
export GITHUB_TOKEN="$token"
"$tmp/meridian" &
server=$!
wait "$server"
