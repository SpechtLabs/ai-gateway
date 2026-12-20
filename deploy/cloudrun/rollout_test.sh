#!/usr/bin/env bash
# Runs rollout.sh against programs that only write down how they were called.
# Nothing here reaches Google Cloud.
#
#   deploy/cloudrun/rollout_test.sh
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

mkdir "${work}/bin"
calls="${work}/calls"

# gcloud answers `describe` with one live revision and one candidate.
cat > "${work}/bin/gcloud" <<'FAKE'
#!/usr/bin/env bash
echo "gcloud $*" >> "${CALLS}"
case "$*" in
  *"services describe"*)
    echo '{"status":{"traffic":[{"revisionName":"aigw-serve-old","percent":100},{"revisionName":"aigw-serve-new","tag":"candidate"}]}}'
    ;;
  *"print-access-token"*) echo token ;;
esac
FAKE

# curl is the question for the share of failed requests.
cat > "${work}/bin/curl" <<'FAKE'
#!/usr/bin/env bash
echo "curl" >> "${CALLS}"
[ "${ERROR_SHARE}" = unreadable ] && exit 22
echo "{\"data\":{\"result\":[{\"value\":[0,\"${ERROR_SHARE}\"]}]}}"
FAKE

cat > "${work}/bin/aigw" <<'FAKE'
#!/usr/bin/env bash
echo "aigw $*" >> "${CALLS}"
FAKE

cat > "${work}/bin/sleep" <<'FAKE'
#!/usr/bin/env bash
echo "sleep $*" >> "${CALLS}"
FAKE

chmod +x "${work}/bin/"*

image="example.com/aigw@sha256:$(printf '0%.0s' {1..64})"
config="gs://example-config/config.yaml#1"
failed=0

# rollout runs the script with a share of failed requests and keeps its exit code.
rollout() {
  local share="$1"
  shift
  : > "${calls}"
  status=0
  env PATH="${work}/bin:${PATH}" CALLS="${calls}" ERROR_SHARE="${share}" \
    PROJECT=example REGION=europe-west4 CANARY_STEPS="10 100" "$@" \
    "${here}/rollout.sh" "${step}" > "${work}/out" 2>&1 || status=$?
}

expect() {
  local name="$1" want="$2"
  if ! grep -qF -- "${want}" "${calls}" "${work}/out"; then
    echo "FAIL ${name}: no line with: ${want}" >&2
    failed=1
  fi
}

refuse() {
  local name="$1" unwanted="$2"
  if grep -qF -- "${unwanted}" "${calls}"; then
    echo "FAIL ${name}: there is a line with: ${unwanted}" >&2
    failed=1
  fi
}

exits() {
  local name="$1" want="$2"
  if [ "${status}" != "${want}" ]; then
    echo "FAIL ${name}: exit ${status}, want ${want}" >&2
    sed 's/^/    /' "${work}/out" >&2
    failed=1
  fi
}

# The order is what protects users: schema, worker, serve without traffic,
# shadow, traffic in steps, and admin last.
step=all
rollout 0 IMAGE="${image}" CONFIG="${config}"
exits "all" 0
order="$(grep -nE 'jobs execute|worker-pools update|--no-traffic|shadow start|shadow report|=10,|=100$|--remove-tags|aigw-admin' "${calls}" | cut -d: -f2- | sed -E 's/.*(jobs execute|worker-pools update|--no-traffic|shadow start|shadow report|=10,|=100$|--remove-tags|aigw-admin).*/\1/' | tr '\n' ' ')"
want="jobs execute worker-pools update --no-traffic shadow start shadow report =10, =100 --remove-tags aigw-admin "
if [ "${order}" != "${want}" ]; then
  echo "FAIL all: the steps ran as: ${order}" >&2
  echo "     want:              ${want}" >&2
  failed=1
fi
expect "all" "--to-revisions aigw-serve-new=10,aigw-serve-old=90"
expect "all" "aigw shadow report --fail-on-diff"

# Too many failed requests send every user back to the old revision, and admin
# keeps the old version.
rollout 0.5 IMAGE="${image}" CONFIG="${config}"
exits "bad canary" 1
expect "bad canary" "--to-revisions aigw-serve-old=100"
expect "bad canary" "more than 0.02 of requests failed"
refuse "bad canary" "aigw-admin"
refuse "bad canary" "aigw-serve-new=100"

# An error rate nobody can read stops the rollout like a bad one.
rollout unreadable IMAGE="${image}" CONFIG="${config}"
exits "unreadable" 1
expect "unreadable" "--to-revisions aigw-serve-old=100"
expect "unreadable" "can't be read"

# A tag can move, and so can an object without a generation.
rollout 0 IMAGE="example.com/aigw:latest" CONFIG="${config}"
exits "image without a digest" 1
expect "image without a digest" "IMAGE needs a digest"
refuse "image without a digest" "gcloud"

rollout 0 IMAGE="${image}" CONFIG="gs://example-config/config.yaml"
exits "config without a generation" 1
refuse "config without a generation" "gcloud"

# Skipping the shadow run leaves its reason in the log.
rollout 0 IMAGE="${image}" CONFIG="${config}" SKIP_SHADOW="provider outage"
exits "skipped shadow" 0
expect "skipped shadow" "shadow: skipped, reason: provider outage"
refuse "skipped shadow" "aigw shadow"

step=rollback
rollout 0
exits "rollback without a revision" 1
expect "rollback without a revision" "set OLD_REVISION"

step=nonsense
rollout 0
exits "unknown step" 1
expect "unknown step" "usage: rollout.sh"

[ "${failed}" = 0 ] && echo "ok: rollout.sh"
exit "${failed}"
