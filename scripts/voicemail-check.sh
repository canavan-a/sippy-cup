#!/usr/bin/env bash
# Is voicemail set up on our VoIP.ms numbers? Read-only: asks the VoIP.ms
# REST API for each DID's call routing and failovers, and the account's
# voicemail boxes. Changes nothing.
#
# Needs SIPPYCUP_API_USER and SIPPYCUP_API_PASSWORD (or _PASSWORD_FILE) in
# the repo's .env, the API enabled in the portal (Main Menu → SOAP and
# REST/JSON API), and this machine's public IP on that page's allow list.
#
#   scripts/voicemail-check.sh
set -euo pipefail
cd "$(dirname "$0")/.."

# Only the two keys we need, without running the rest of .env.
val() { [ -f .env ] || return 0; sed -n "s/^$1=//p" .env | tail -1 | sed 's/^["'\'']//;s/["'\'']$//'; }
user=${SIPPYCUP_API_USER:-$(val SIPPYCUP_API_USER)}
pass=${SIPPYCUP_API_PASSWORD:-$(val SIPPYCUP_API_PASSWORD)}
pfile=${SIPPYCUP_API_PASSWORD_FILE:-$(val SIPPYCUP_API_PASSWORD_FILE)}
[ -z "$pass" ] && [ -n "$pfile" ] && pass=$(<"$pfile")
if [ -z "$user" ] || [ -z "$pass" ]; then
  echo "Put SIPPYCUP_API_USER and SIPPYCUP_API_PASSWORD in .env (it's git-ignored) and run again." >&2
  exit 1
fi

api() {
  # The password goes in curl's config on stdin, not the command line, so
  # it doesn't show up in ps.
  printf 'url = "https://voip.ms/api/v1/rest.php"\nget\ndata-urlencode = "api_username=%s"\ndata-urlencode = "api_password=%s"\n' "$user" "$pass" |
    curl -sS --fail --max-time 20 -K - --data-urlencode "method=$1" "${@:2}"
}

check() {
  local r status
  r=$(api "$@")
  status=$(jq -r .status <<<"$r")
  # "No boxes" is an answer, not a failure.
  if [ "$status" = no_mailbox ]; then printf '{"voicemails":[]}'; return 0; fi
  if [ "$status" != success ]; then
    case $status in
      ip_not_enabled) echo "VoIP.ms refused: this machine's IP isn't on the API allow list (portal → SOAP and REST/JSON API)." >&2 ;;
      invalid_credentials) echo "VoIP.ms refused: wrong API user or API password." >&2 ;;
      *) echo "VoIP.ms said: $status" >&2 ;;
    esac
    return 1
  fi
  printf '%s' "$r"
}

echo "== Voicemail boxes"
boxes=$(check getVoicemails || true)
if [ -n "$boxes" ]; then
  jq -r '.voicemails[]? | "  box \(.mailbox)  \(.name)  · email: \(if (.email // "") == "" then "none" else .email end) · attach audio: \(.attach_message // "?")"' <<<"$boxes"
  [ "$(jq '.voicemails | length' <<<"$boxes")" = 0 ] && echo "  (no voicemail boxes on the account)"
else
  exit 1
fi

echo
echo "== What each number does with a call"
dids=$(check getDIDsInfo)
jq -r '.dids[]? | "  \(.did)  \(.description // "")\n    routing:           \(.routing)\n    if no answer:      \(.failover_noanswer // "none")\n    if busy:           \(.failover_busy // "none")\n    if unreachable:    \(.failover_unreachable // "none")\n    voicemail box:     \(if (.voicemail // "") == "" or .voicemail == "none" then "none" else .voicemail end)"' <<<"$dids"

echo
echo "Reading it: routing or a failover of \"vm:<box>\" sends callers to that"
echo "voicemail box. sippy turns calls away to the DID's failovers when no app"
echo "is open, so voicemail there is what catches those calls."
