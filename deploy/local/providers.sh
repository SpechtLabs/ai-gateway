#!/usr/bin/env bash
# Says whether requests to the local stack cost money, from the environment
# of the containers that run right now. The compose file and the shell only
# say what the next start would do: after a start that failed, the stack of
# the start before it is still up, with the keys it got then.
#
#   deploy/local/providers.sh              the last line is MOCK ONLY or REAL PROVIDERS
#   deploy/local/providers.sh --mock-only  fails unless it is MOCK ONLY
#
# It fails when no gateway runs or a container can't be read, because then
# nothing is known. The value of a key is never printed.
set -euo pipefail

compose=(docker compose -f "$(cd "$(dirname "$0")/.." && pwd)/compose.yaml")

# billed reads lines of NAME=value and prints the upstreams of
# deploy/local/aigw.yaml whose key has a value, each with a space before it.
billed() {
  awk '
    index($0, "ANTHROPIC_API_KEY=") == 1 && length($0) > length("ANTHROPIC_API_KEY=") { anthropic = 1 }
    index($0, "AI_GATEWAY_API_KEY=") == 1 && length($0) > length("AI_GATEWAY_API_KEY=") { vercel = 1 }
    END { printf "%s%s\n", anthropic ? " anthropic" : "", vercel ? " vercel" : "" }
  '
}

# environment prints the variables of every running container of the stack.
# Only billed reads them.
environment() {
  local container
  for container in "$@"; do
    docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "${container}"
  done
}

main() {
  local mode="${1:-}" gateways containers variables real

  if [ -n "${mode}" ] && [ "${mode}" != "--mock-only" ]; then
    echo "providers.sh takes no argument or --mock-only, not ${mode}." >&2
    return 2
  fi

  if ! gateways="$("${compose[@]}" ps -q serve)" || ! containers="$("${compose[@]}" ps -q)"; then
    echo "NOT KNOWN: docker did not say which containers run. Check that docker is up." >&2
    return 1
  fi

  if [ -z "${gateways}" ]; then
    echo "NOT RUNNING: no gateway of the local stack is up. Start it with \`mise run dev:up\`." >&2
    return 1
  fi

  # shellcheck disable=SC2086 # One container ID per word.
  if ! variables="$(environment ${containers})"; then
    echo "NOT KNOWN: a container of the local stack could not be read, so nobody knows whether it has a key. Run \`mise run dev:up\` again." >&2
    return 1
  fi

  real="$(billed <<< "${variables}")"

  if [ -z "${real}" ]; then
    echo "MOCK ONLY: no real provider has a key, so no request is billed."
    return 0
  fi

  echo "REAL PROVIDERS: requests to${real} are billed. Claude models go there before the mock."

  if [ "${mode}" = "--mock-only" ]; then
    echo "Stopped, because the running stack would send billed requests. Take the keys out of deploy/.env and the shell, then run \`mise run dev:up\` until it ends with MOCK ONLY." >&2
    return 1
  fi
}

main "$@"
