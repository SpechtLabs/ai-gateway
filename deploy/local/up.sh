#!/usr/bin/env bash
# Builds and starts the local stack, and ends with the line that says
# whether requests cost money: MOCK ONLY or REAL PROVIDERS. It is what
# `mise run dev:up` runs.
#
# When the build or the start fails it says so, still says what the stack
# that is left running would do, and fails: a start that failed leaves the
# stack of the start before it up, with the keys it got then.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"

if ! docker compose -f "${here}/../compose.yaml" up -d --build --wait; then
  echo "FAILED: the stack was not built or did not start. What runs now, if anything, is the stack of an earlier start:" >&2
  "${here}/providers.sh" || true
  exit 1
fi

"${here}/providers.sh"
