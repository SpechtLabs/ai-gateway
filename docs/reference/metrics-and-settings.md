---
title: Metrics and settings
order: 10
icon: mdi:gauge
---

The names below are the ones Prometheus sees at `/metrics`.
`serve` and `admin` hide that path from requests to their public host name.
The same metrics leave through OTLP if an endpoint is set.

## Metrics of `serve`

| Metric | Labels | Meaning |
|---|---|---|
| `aigw_requests_total` | `upstream`, `model`, `status` | Finished requests |
| `aigw_requests_refused_total` | `status` | Requests refused before any upstream was called |
| `aigw_requests_degraded_total` | | Requests decided without Redis |
| `aigw_open_requests` | | Requests in flight on this replica |
| `aigw_request_overhead_seconds` | | Histogram of the time the gateway adds before it calls the upstream |
| `aigw_first_byte_seconds` | `upstream`, `model` | Histogram of the time until the upstream answers |
| `aigw_upstream_errors_total` | `upstream`, `kind` | Failed calls. One request can have several |
| `aigw_failovers_total` | `from`, `to`, `reason` | Requests that moved to another upstream |
| `aigw_encrypted_content_rejected_total` | `upstream` | Encrypted content an upstream refused although the gateway had checked it |
| `aigw_policy_errors_total` | | Policies that could not be evaluated. Those requests are refused |
| `aigw_tokens_total` | `upstream`, `model`, `kind` | Tokens. `kind` is `input`, `output`, `cache_read` or `cache_write` |
| `aigw_cost_micros_total` | `upstream`, `model` | Spend in millionths of a US dollar |

A counter appears with its first event.
No label holds a user, because thousands of them would overload the metrics store. Use the usage API for that.

## Metrics of `worker`

The workers all watch the same shared state, so combine them with `max` and not `sum`.

| Metric | Labels | Meaning |
|---|---|---|
| `aigw_events_pending` | | Usage events that wait in Redis |
| `aigw_events_oldest_seconds` | | Age of the oldest event that waits |
| `aigw_spend_micros` | `window` | Spend of everyone together, in millionths of a US dollar |
| `aigw_spend_alert` | `window`, `level` | 1 while a spend alert is on |
| `aigw_document_invalid` | `document` | 1 while the limits or policies can't be used and an older version is active |
| `aigw_proof_valid` | `upstream` | 1 while an upstream is proven to keep nothing |
| `aigw_quota_used_ratio` | `upstream`, `model` | Share of a quota used in the last minute. The base is the limit the gateway trusts right now, which is lower for a while after an unexpected 429 |

## Environment variables

| Variable | Used by | Meaning |
|---|---|---|
| `AIGW_CONFIG` | every command | The configuration: a path, or `gs://bucket/object#generation`. The flag `--config` wins |
| `AIGW_GATEWAY` | `login`, `setup` | The address of the gateway. An address on the command line wins |
| `AIGW_ADMIN_URL` | `shadow`, `usage get` | The address of the admin role. The flag `--address` wins. Without both, the commands use the one `aigw login <gateway>` remembered |
| `AIGW_TOKEN` | `shadow`, `usage get` | A token for pipelines. Without it, the commands use the session of `aigw login` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `serve`, `worker`, `admin` | Where traces and metrics go, over gRPC |

The configuration can contain `${NAME}` and `${NAME:-default}` for any other variable.
`aigw config schema` prints a JSON Schema of the file for editors.

## Ports

Each role listens on one port.
`/healthz` says that the process runs, and `/readyz` that it can take requests.

| Role | Port |
|---|---|
| `serve` | 8080 |
| `worker` | 8081 |
| `admin` | 8082 |
