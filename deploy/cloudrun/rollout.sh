#!/usr/bin/env bash
# Rolls out one version of the gateway on Cloud Run, as described under
# "Shadow mode and rollouts" in docs/project/design.md.
#
#   PROJECT=... REGION=... IMAGE=...@sha256:... CONFIG=gs://bucket/object#generation \
#     deploy/cloudrun/rollout.sh all
#
# Steps: migrate, deploy, shadow, canary, finish. `all` runs them in order and
# goes back to the old revision when the canary fails. `rollback` does that by
# hand.
set -euo pipefail

NAME="${NAME:-aigw}"
TAG="${TAG:-candidate}"
SHADOW_SAMPLE="${SHADOW_SAMPLE:-10%}"
SHADOW_TIME="${SHADOW_TIME:-1h}"
CANARY_STEPS="${CANARY_STEPS:-1 10 50 100}"
CANARY_WAIT="${CANARY_WAIT:-600}"           # seconds per step
CANARY_MAX_ERRORS="${CANARY_MAX_ERRORS:-0.02}" # share of 5xx

say() { printf '%s\n' "$*" >&2; }
fail() { say "error: $*"; exit 1; }

require() {
  local variable
  for variable in "$@"; do
    [ -n "${!variable:-}" ] || fail "set ${variable}"
  done
}

run() { gcloud --project "${PROJECT}" --quiet "$@"; }

check_version() {
  require IMAGE CONFIG
  [[ "${IMAGE}" =~ @sha256:[0-9a-f]{64}$ ]] || fail "IMAGE needs a digest, because a tag can move"
  [[ "${CONFIG}" =~ ^gs://[^/]+/.+#[0-9]+$ ]] || fail "CONFIG needs a generation: gs://bucket/object#generation"
}

# The revision that serves most users. Empty when traffic follows the latest.
live_revision() {
  run run services describe "${NAME}-serve" --region "${REGION}" --format json |
    jq -r '[.status.traffic[] | select((.percent // 0) > 0)] | max_by(.percent) | .revisionName // empty'
}

candidate_revision() {
  run run services describe "${NAME}-serve" --region "${REGION}" --format json |
    jq -r --arg tag "${TAG}" '.status.traffic[] | select(.tag == $tag) | .revisionName'
}

migrate() {
  check_version
  say "migrate: schema changes the running version can live with"
  run run jobs update "${NAME}-migrate" --region "${REGION}" \
    --image "${IMAGE}" --args "migrate,--config,${CONFIG}"
  run run jobs execute "${NAME}-migrate" --region "${REGION}" --wait
}

# The worker comes first: it has to accept events of both versions. Cloud Run
# starts no revision whose /readyz doesn't answer, so a broken config ends here.
deploy() {
  check_version
  say "deploy: worker"
  run beta run worker-pools update "${NAME}-worker" --region "${REGION}" \
    --container aigw --image "${IMAGE}" --args "worker,--config,${CONFIG}"
  say "deploy: serve, without traffic, as ${TAG}"
  run run services update "${NAME}-serve" --region "${REGION}" --no-traffic --tag "${TAG}" \
    --container aigw --image "${IMAGE}" --args "serve,--config,${CONFIG}"
}

# Set SKIP_SHADOW to the reason in an emergency. CI keeps it in its log.
shadow() {
  if [ -n "${SKIP_SHADOW:-}" ]; then
    say "shadow: skipped, reason: ${SKIP_SHADOW}"
    return
  fi
  say "shadow: ${SHADOW_SAMPLE} of requests for ${SHADOW_TIME}"
  aigw shadow start --tag "${TAG}" --sample "${SHADOW_SAMPLE}" --for "${SHADOW_TIME}"
  sleep "$(seconds "${SHADOW_TIME}")"
  aigw shadow report --fail-on-diff ${SHADOW_ACCEPT:+--accept "${SHADOW_ACCEPT}"}
}

seconds() {
  case "$1" in
    *h) echo $((${1%h} * 3600)) ;;
    *m) echo $((${1%m} * 60)) ;;
    *s) echo "${1%s}" ;;
    *) fail "write the time as 90s, 30m or 1h, not $1" ;;
  esac
}

# Share of 5xx answers of a revision since the last step. No traffic counts as
# no errors.
error_share() {
  local revision="$1" window="$2" series
  series="run_googleapis_com:request_count{monitored_resource=\"cloud_run_revision\",revision_name=\"${revision}\""
  curl --silent --show-error --fail --get \
    --header "Authorization: Bearer $(gcloud auth print-access-token)" \
    --data-urlencode "query=(sum(increase(${series},response_code_class=\"5xx\"}[${window}s])) or vector(0)) / clamp_min(sum(increase(${series}}[${window}s])) or vector(0), 1)" \
    "https://monitoring.googleapis.com/v1/projects/${PROJECT}/location/global/prometheus/api/v1/query" |
    jq -er '.data.result[0].value[1]'
}

canary() {
  local old new percent share
  old="${OLD_REVISION:-$(live_revision)}"
  new="$(candidate_revision)"
  [ -n "${new}" ] || fail "no revision has the tag ${TAG}, run deploy first"
  [ "${new}" != "${old}" ] || fail "${new} already serves all users"
  say "canary: from ${old} to ${new}"

  for percent in ${CANARY_STEPS}; do
    say "canary: ${percent}%"
    if [ "${percent}" = 100 ]; then
      run run services update-traffic "${NAME}-serve" --region "${REGION}" --to-revisions "${new}=100"
    else
      run run services update-traffic "${NAME}-serve" --region "${REGION}" \
        --to-revisions "${new}=${percent},${old}=$((100 - percent))"
    fi
    sleep "${CANARY_WAIT}"

    # An answer we can't read stops the rollout, like a bad one.
    if ! share="$(error_share "${new}" "${CANARY_WAIT}")"; then
      OLD_REVISION="${old}" rollback
      fail "the error rate of ${new} can't be read"
    fi
    say "canary: ${share} of requests failed"
    if jq -en --arg share "${share}" --arg limit "${CANARY_MAX_ERRORS}" '($share | tonumber) > ($limit | tonumber)' > /dev/null; then
      OLD_REVISION="${old}" rollback
      fail "more than ${CANARY_MAX_ERRORS} of requests failed on ${new}"
    fi
  done
}

# Requests that are running stay on their revision until they end.
rollback() {
  require OLD_REVISION
  say "rollback: to ${OLD_REVISION}"
  run run services update-traffic "${NAME}-serve" --region "${REGION}" --to-revisions "${OLD_REVISION}=100"
}

# An old revision with a tag would keep answering with old access rules.
finish() {
  check_version
  say "finish: remove the tag, update admin"
  run run services update-traffic "${NAME}-serve" --region "${REGION}" --remove-tags "${TAG}"
  run run services update "${NAME}-admin" --region "${REGION}" \
    --container aigw --image "${IMAGE}" --args "admin,--config,${CONFIG}"
}

require PROJECT REGION

case "${1:-}" in
  migrate | deploy | shadow | canary | rollback | finish) "$1" ;;
  all)
    migrate
    deploy
    shadow
    canary
    finish
    ;;
  *) fail "usage: rollout.sh all|migrate|deploy|shadow|canary|finish|rollback" ;;
esac
