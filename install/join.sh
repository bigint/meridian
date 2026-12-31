
# Every server joins Meridian, the control server too.

joined() {
  [ -n "$(setting MERIDIAN_TOKEN)" ] && [ -n "$(setting MERIDIAN_SERVER_ID)" ]
}

identity_body() {
  jq -nc --arg k "$server_key" --arg p "$private_address" --arg n "$private_name" \
    '{key: $k} + (if $p == "" then {} else {private_address: $p} end) + (if $n == "" then {} else {private_name: $n} end)'
}

# enter_network: sends Meridian this server's identity and saves the subnet
# it gives back. The token reaches curl on stdin. Once Meridian deleted the
# server (401), a new join line joins it again (rejoin=yes), with the new
# token's roles.
enter_network() {
  en_url="${join_url:-$(setting MERIDIAN_URL)}"
  en_answer="$(mktemp)"
  en_status="$(printf 'header = "Authorization: Bearer %s"\n' "$(setting MERIDIAN_TOKEN)" |
    curl -sS -o "$en_answer" -w '%{http_code}' --max-time 15 -K - -X PUT -H 'Content-Type: application/json' \
      --data-raw "$(identity_body)" "$en_url/agent/node" 2>/dev/null)" || en_status=""
  answer="$(cat "$en_answer")"
  rm -f "$en_answer"
  case "$en_status" in
    2??) ;;
    400 | 409)
      reason="$(printf '%s' "$answer" | jq -r '(.errors // []) | join("; ")' 2>/dev/null || true)"
      die "Meridian at $en_url didn't take this server: ${reason:-HTTP $en_status}"
      ;;
    401)
      if [ -n "$token" ]; then
        rejoin=yes
        return 0
      elif has_role control; then
        die "Meridian's records don't hold this server. If you're restoring a backup, load its records, then run this again. If those records are lost, take MERIDIAN_TOKEN and MERIDIAN_SERVER_ID out of $ENV_FILE, then run this again"
      fi
      die "Meridian at $en_url no longer knows this server: run a new join line from Servers → Add server"
      ;;
    *)
      say "Meridian didn't answer: keeping this server's subnet."
      return 0
      ;;
  esac
  fresh="$(printf '%s' "$answer" | jq -r '.subnet // ""')"
  if [ -n "$fresh" ]; then save MERIDIAN_SUBNET "$fresh"; else forget MERIDIAN_SUBNET; fi
}

join() {
  step "Joining ${join_url:-$(setting MERIDIAN_URL)}"
  if joined; then
    enter_network
    if [ "$rejoin" = no ]; then
      say "Already joined as server $(setting MERIDIAN_SERVER_ID), as $roles."
      [ -z "$token" ] || has_role control ||
        say "To change its roles, delete it in Meridian, then run a new join line."
      return
    fi
    say "Meridian no longer knows server $(setting MERIDIAN_SERVER_ID); joining again."
  fi
  [ -n "$join_url" ] && [ -n "$token" ] || die "this server hasn't joined Meridian: run the join line from Servers → Add server"
  mkdir -p "$NODE_STATE"
  chmod 0700 "$NODE_STATE"
  # The token goes to jq in its environment and to curl on stdin: never in
  # the process list.
  body="$(MERIDIAN_JOIN_TOKEN="$token" jq -nc --arg h "$(hostname)" --arg m "$(cat /etc/machine-id)" --argjson identity "$(identity_body)" \
    '{token: env.MERIDIAN_JOIN_TOKEN, hostname: $h, machine_id: $m, identity: $identity}')"
  errors="$(mktemp)"
  if ! result="$(printf '%s' "$body" | curl -sS --fail-with-body -X POST -H 'Content-Type: application/json' --data-binary @- "$join_url/agent/join" 2>"$errors")"; then
    reason="$(printf '%s' "$result" | jq -r '.error // empty' 2>/dev/null || true)"
    [ -n "$reason" ] || reason="$(cat "$errors")"
    rm -f "$errors"
    die "Meridian at $join_url didn't take this server: ${reason:-no answer}"
  fi
  rm -f "$errors"
  roles="$(printf '%s' "$result" | jq -r '.roles | sort | join(",")')"
  save MERIDIAN_URL "$join_url"
  save MERIDIAN_TOKEN "$(printf '%s' "$result" | jq -r .agent_token)"
  save MERIDIAN_SERVER_ID "$(printf '%s' "$result" | jq -r .server_id)"
  save MERIDIAN_ROLES "$roles"
  subnet="$(printf '%s' "$result" | jq -r '.subnet // ""')"
  if [ -n "$subnet" ]; then save MERIDIAN_SUBNET "$subnet"; else forget MERIDIAN_SUBNET; fi
  say "Joined as server $(setting MERIDIAN_SERVER_ID), as $roles${subnet:+, its containers on $subnet}."
}
