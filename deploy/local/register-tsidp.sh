#!/usr/bin/env bash
# Registers this stack as an app at a tsidp, and writes the result to
# deploy/.env. Run it once, from a device in the tailnet:
#
#   mise run dev:tsidp https://idp.example.ts.net
set -euo pipefail

issuer="${1:?Pass the address of your tsidp, such as https://idp.example.ts.net}"
issuer="${issuer%/}"
env_file="$(cd "$(dirname "$0")/.." && pwd)/.env"

if [[ -f "$env_file" ]] && grep -qE '^AIGW_(OIDC|TSIDP)_CLIENT_ID=.' "$env_file"; then
  echo "deploy/.env already has a tsidp client. Delete its AIGW_OIDC_* lines to register a new one." >&2
  exit 1
fi

# The web UI answers the sign-in at the address of the stack.
public="$(sed -n 's/^AIGW_PUBLIC_URL=//p' "$env_file" 2>/dev/null | tail -1)"
public="${public:-http://localhost:8080}"

if ! answer="$(curl --silent --show-error --fail-with-body --max-time 15 "$issuer/register" \
  --header 'Content-Type: application/json' \
  --data '{"client_name":"aigw local","redirect_uris":["http://localhost:8765/callback","'"${public%/}"'/auth/callback"],"grant_types":["authorization_code","refresh_token"],"response_types":["code"]}')"; then
  echo "tsidp refused: $answer" >&2
  echo "Your tailnet policy has to grant you allow_dcr in tailscale.com/cap/tsidp." >&2
  exit 1
fi

field() { python3 -c 'import json, sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1" <<<"$answer"; }
client_id="$(field client_id)"
client_secret="$(field client_secret)"

umask 077
touch "$env_file"
chmod 600 "$env_file"
kept="$(grep -vE '^AIGW_(OIDC_(ISSUER|CLIENT_ID|CLIENT_SECRET)|TSIDP_(ISSUER|CLIENT_ID)|UI_(ISSUER|CLIENT_ID|CLIENT_SECRET)|CLI_(ISSUER|CLIENT_ID|TOKEN)|LOGIN_(ISSUER|CLIENT_ID|CLIENT_SECRET|TOKEN))=' "$env_file" || true)"
cat >"$env_file" <<EOF
$kept

AIGW_OIDC_ISSUER=$issuer
AIGW_OIDC_CLIENT_ID=$client_id
AIGW_OIDC_CLIENT_SECRET=$client_secret
EOF

echo "Registered for $public and the command line. Next: mise run dev:up && mise run dev:login"
