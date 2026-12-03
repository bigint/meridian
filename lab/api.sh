# Meridian's HTTP API for the lab's scripts, signed in with a cookie jar.
# Source it, define api_fail MESSAGE (it must exit), call api_sign_in, and
# call api_cleanup on exit. MERIDIAN_API names Meridian (http://localhost:3000).
# shellcheck shell=bash

API="${MERIDIAN_API:-http://localhost:3000}"
api_jar="$(mktemp)"
api_body="$(mktemp)"

api_cleanup() { rm -f "$api_jar" "$api_body"; }

# api_call METHOD PATH [JSON]: the HTTP status on stdout, the body in
# $api_body; 000 when Meridian can't be reached.
api_call() {
  local status
  status="$(curl -sS -o "$api_body" -w '%{http_code}' -b "$api_jar" -c "$api_jar" -X "$1" \
    -H "Origin: $API" -H 'Content-Type: application/json' ${3:+--data "$3"} "$API$2" 2>/dev/null)" || status=000
  echo "$status"
}

# api_error: Meridian's error in $api_body, or the body itself.
api_error() { jq -r '.error? // .' "$api_body" 2>/dev/null || cat "$api_body"; }

# api METHOD PATH [JSON]: the response body on stdout; fails on a status
# other than 2xx, naming the status and Meridian's error.
api() {
  local status
  status="$(api_call "$@")"
  case "$status" in
    000) api_fail "$1 $2: can't reach Meridian at $API" ;;
    2??) cat "$api_body" ;;
    *) api_fail "$1 $2 answered $status: $(api_error)" ;;
  esac
}

# api_sign_in signs in with MERIDIAN_EMAIL and MERIDIAN_PASSWORD, or
# lab/.secrets/meridian_test_email and meridian_test_password.
api_sign_in() {
  local secrets email password
  secrets="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/.secrets"
  email="${MERIDIAN_EMAIL:-$(cat "$secrets/meridian_test_email" 2>/dev/null || true)}"
  password="${MERIDIAN_PASSWORD:-$(cat "$secrets/meridian_test_password" 2>/dev/null || true)}"
  [ -n "$email" ] && [ -n "$password" ] ||
    api_fail "no login: set MERIDIAN_EMAIL and MERIDIAN_PASSWORD, or put them in lab/.secrets/meridian_test_email and meridian_test_password"
  api POST /api/session "$(jq -nc --arg e "$email" --arg p "$password" '{email_address: $e, password: $p}')" >/dev/null
}
