#!/usr/bin/env bash
# Runs providers.sh against a docker that only reads files, so that no stack
# has to be up and no key is anywhere near it.
#
#   deploy/local/providers_test.sh
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

mkdir "${work}/bin" "${work}/containers"

# `compose ps -q serve` lists the gateways, `compose ps -q` everything that
# runs, and `inspect` prints the file of one container.
cat > "${work}/bin/docker" <<'FAKE'
#!/usr/bin/env bash
[ -n "${DOCKER_DOWN:-}" ] && exit 1
case "$*" in
  compose*" up -d --build --wait") [ -z "${START_FAILS:-}" ] || { echo "the build failed" >&2; exit 17; } ;;
  compose*"ps -q serve") printf '%s\n' ${GATEWAYS} ;;
  compose*"ps -q") printf '%s\n' ${RUNNING} ;;
  inspect*) cat "${CONTAINERS}/${!#}" ;;
  *) echo "the fake docker does not know: $*" >&2; exit 64 ;;
esac
FAKE
chmod +x "${work}/bin/docker"

marker="sk-do-not-print-this"
plain="OTEL_SERVICE_NAME=aigw
ANTHROPIC_API_KEY=
AI_GATEWAY_API_KEY=
PATH=/usr/bin"

printf '%s\n' "${plain}" > "${work}/containers/mock1"
printf '%s\n' "${plain}" > "${work}/containers/mock2"
printf 'ANTHROPIC_API_KEY=%s\nAI_GATEWAY_API_KEY=\n' "${marker}" > "${work}/containers/anthropic"
printf 'ANTHROPIC_API_KEY=\nAI_GATEWAY_API_KEY=%s\n' "${marker}" > "${work}/containers/vercel"
printf 'PATH=/usr/bin\n' > "${work}/containers/bare"
# A name that only starts or ends like a key, and a key that is spaces.
printf 'MY_ANTHROPIC_API_KEY=x\nANTHROPIC_API_KEY_FILE=/run/key\nNOTE=ANTHROPIC_API_KEY=x\n' > "${work}/containers/lookalike"
printf 'ANTHROPIC_API_KEY=  \n' > "${work}/containers/spaces"

failed=0

# check <name> <gateways> <running> <argument> <want exit> <want last line of stdout>
# SCRIPT chooses up.sh in place of providers.sh.
check() {
  local name="$1" gateways="$2" running="$3" argument="$4" want_exit="$5" want_line="$6"
  local output status=0 last

  # shellcheck disable=SC2086 # No argument at all when it is empty.
  output="$(PATH="${work}/bin:${PATH}" CONTAINERS="${work}/containers" GATEWAYS="${gateways}" RUNNING="${running}" \
    DOCKER_DOWN="${DOCKER_DOWN:-}" START_FAILS="${START_FAILS:-}" "${here}/${SCRIPT:-providers.sh}" ${argument} 2> "${work}/stderr")" || status=$?
  last="$(printf '%s\n' "${output}" | tail -n 1)"

  if [ "${status}" != "${want_exit}" ] || [ "${last}" != "${want_line}" ]; then
    echo "FAIL ${name}: exit ${status} with last line \"${last}\", want exit ${want_exit} with \"${want_line}\""
    failed=1
  elif grep -q "${marker}" <<< "${output}" || grep -q "${marker}" "${work}/stderr"; then
    echo "FAIL ${name}: the output has the value of a key"
    failed=1
  else
    echo "ok   ${name}"
  fi
}

mock="MOCK ONLY: no real provider has a key, so no request is billed."

check "no key anywhere" "mock1 mock2" "mock1 mock2 bare" "" 0 "${mock}"
check "no key, and only that is allowed" "mock1" "mock1" "--mock-only" 0 "${mock}"
check "a container without the variables" "bare" "bare" "" 0 "${mock}"
check "names that only look like a key" "mock1" "mock1 lookalike" "" 0 "${mock}"
check "one gateway of three has a key" "mock1 anthropic mock2" "mock1 anthropic mock2" "" 0 \
  "REAL PROVIDERS: requests to anthropic are billed. Claude models go there before the mock."
check "the other key" "vercel" "vercel" "" 0 \
  "REAL PROVIDERS: requests to vercel are billed. Claude models go there before the mock."
check "both keys, in two containers" "anthropic vercel" "anthropic vercel" "" 0 \
  "REAL PROVIDERS: requests to anthropic vercel are billed. Claude models go there before the mock."
check "a key in a container that is no gateway" "mock1" "mock1 anthropic" "" 0 \
  "REAL PROVIDERS: requests to anthropic are billed. Claude models go there before the mock."
check "a key of spaces counts as a key" "spaces" "spaces" "" 0 \
  "REAL PROVIDERS: requests to anthropic are billed. Claude models go there before the mock."
check "a key, and only the mock is allowed" "anthropic" "anthropic" "--mock-only" 1 \
  "REAL PROVIDERS: requests to anthropic are billed. Claude models go there before the mock."
check "nothing runs" "" "" "" 1 ""
check "nothing runs, and only the mock is allowed" "" "" "--mock-only" 1 ""
check "a container that can't be read" "mock1" "mock1 gone" "--mock-only" 1 ""
check "an argument it doesn't have" "mock1" "mock1" "--real" 2 ""
DOCKER_DOWN=1 check "docker is down" "mock1" "mock1" "" 1 ""

# up.sh is `mise run dev:up`. Its last line comes from what runs, also after
# a start that failed and left an older stack up.
real="REAL PROVIDERS: requests to anthropic are billed. Claude models go there before the mock."

SCRIPT=up.sh check "a start that worked, without keys" "mock1" "mock1 mock2" "" 0 "${mock}"
SCRIPT=up.sh check "a start that worked, with a key" "anthropic" "anthropic" "" 0 "${real}"
SCRIPT=up.sh START_FAILS=1 check "a failed start over a stack with a key" "anthropic" "anthropic mock1" "" 1 "${real}"
SCRIPT=up.sh START_FAILS=1 check "a failed start over a stack without keys" "mock1" "mock1" "" 1 "${mock}"
SCRIPT=up.sh START_FAILS=1 check "a failed start with nothing left running" "" "" "" 1 ""

if ! grep -q "^FAILED: " "${work}/stderr"; then
  echo "FAIL a failed start does not say that it failed"
  failed=1
fi

exit "${failed}"
