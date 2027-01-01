---
title: Metrics and settings
icon: mdi:gauge
---

Every metric the gateway exports, the environment variables it reads, and the ports it listens on.
The names below are the ones Prometheus sees at `/metrics`, on the port of each role.
`serve` and `admin` answer that path with 404 for requests to their public host name, once `server.publicURL` or the admin's address is set.
The same metrics leave through OTLP if an endpoint is set.
[Watch the gateway](../guides/operate/observe.md) shows how to use them, and `aigw dashboard get` prints a dashboard built on them.

## Metrics of `serve`

| Metric | Labels | Meaning |
|---|---|---|
| `aigw_requests_total` | `upstream`, `model`, `status`, `client` | Requests that passed sign-in, policy, model access and the data rules, by the HTTP status the client got. A request refused after that, by a budget, a limit, a block or a secret, counts here and in the next row |
| `aigw_requests_refused_total` | `status`, `reason` | Requests refused before any upstream was called. `reason` follows from the status, see below |
| `aigw_requests_degraded_total` | | Requests decided without Redis |
| `aigw_mcp_tool_calls_total` | `server`, `decision` | Calls of tools of MCP servers. `decision` is `allowed`, `flagged`, `redacted` or `denied`. The tool is no label, because a client chooses its name; the [log of tool calls](mcp.md) has it |
| `aigw_mcp_tool_call_duration_seconds` | `server`, `decision` | Time until the last byte of the answer to a tool call, streamed answers included |
| `aigw_mcp_open_requests` | | Requests to MCP servers under way on this replica. A stream counts for as long as it is open, the ones of the next row included |
| `aigw_mcp_listening_streams` | | Streams on which MCP clients wait to hear that their tools changed, on this replica. One person has 16 at most |
| `aigw_mcp_call_records_dropped_total` | | Records of tool calls that were lost on the way to Redis. The calls are still counted in `aigw_mcp_tool_calls_total`; only their line in the log is missing |
| `aigw_refusal_records_dropped_total` | | Records of refused requests that were lost on the way to Redis, because it was slow or away. The refusals are still counted in `aigw_requests_refused_total`; only their entry in the list of refusals is missing |
| `aigw_open_requests` | | Requests in flight on this replica |
| `aigw_request_overhead_seconds` | | Histogram of the time the gateway adds before it calls the upstream |
| `aigw_first_byte_seconds` | `upstream`, `model` | Histogram of the time until the upstream answers |
| `aigw_request_duration_seconds` | `upstream`, `model` | Histogram of the time until the last byte of an answer |
| `aigw_upstream_errors_total` | `upstream`, `kind` | Failed calls. One request can have several. `kind` is `rate_limit`, `server_error`, `timeout` or `auth`, or starts with `stream_` for an error inside a stream that had begun |
| `aigw_failovers_total` | `from`, `to`, `reason` | Requests that moved to another upstream. `reason` is the `kind` of the failed call, or `unsuitable` when only this upstream couldn't serve the request |
| `aigw_encrypted_content_rejected_total` | `upstream` | Encrypted content an upstream refused although the gateway had checked it |
| `aigw_policy_errors_total` | | Policies that could not be evaluated. Those requests are refused |
| `aigw_tokens_total` | `upstream`, `model`, `kind`, `client` | Tokens. `kind` is `input`, `output`, `cache_read` or `cache_write` |
| `aigw_cost_micros_total` | `upstream`, `model`, `client` | Spend in millionths of a US dollar |

A counter appears with its first event.

`reason` of a refusal is one word:

| `reason` | Status | Means |
|---|---|---|
| `sign_in` | 401 | No token, or one the gateway doesn't accept |
| `access` | 403 | No access to the model, a blocked user, a policy, a secret, or no proof of zero data retention |
| `budget` | 429 | A budget is used up |
| `limit` | 429 | Too many requests at once, or every quota is full |
| `not_found` | 404 | A model or a path that doesn't exist |
| `request` | other 4xx | The request can't be served as written |
| `gateway` | 5xx | The gateway couldn't decide, for example without Redis |

`client` is `claude-code`, `codex`, `kilo`, `opencode`, `pi`, `zed`, `other` for every other program, or `unknown` for a request that names none.
Programs name themselves, so the gateway keeps the label to the names it knows; a label must not have as many values as there are scripts.
No label holds a user, because thousands of them would overload the metrics store.
Use the usage API for that.

Over OTLP the metrics leave every 15 seconds, and every replica names itself in `service.instance.id`.

## Metrics of `worker`

The workers all watch the same shared state, so combine them with `max` and not `sum`.

| Metric | Labels | Meaning |
|---|---|---|
| `aigw_events_pending` | | Usage events that wait in Redis |
| `aigw_events_oldest_seconds` | | Age of the oldest event that waits |
| `aigw_spend_micros` | `window` | Spend of everyone together in the running `day`, `week` and `month`, in millionths of a US dollar. Set with or without a spend alert |
| `aigw_spend_alert` | `window`, `level` | 1 while a spend alert is on |
| `aigw_document_invalid` | `document` | 1 while the limits or policies can't be used and an older version is active |
| `aigw_proof_valid` | `upstream` | 1 while an upstream is proven to keep nothing |
| `aigw_redis_evicts` | `policy` | 1 while Redis drops keys when its memory is full, with its `maxmemory-policy` as the label. 0 with `noeviction`, which is what the gateway needs |
| `aigw_quota_used_ratio` | `upstream`, `model` | Share of a quota used in the last minute. The base is the limit the gateway trusts right now, which is lower for a while after an unexpected 429 |

## Content on the span of a request

The span of a request names the provider in `gen_ai.provider.name` and the program that asked in `gen_ai.agent.name`, with the subagent's name where the program sent one.
The attributes below exist only with `telemetry.content` at `redacted` or `full`, and never for a request under `retention: none`.
[Content in traces is a setting](../understanding/data.md#content-in-traces-is-a-setting) explains them.

| Attribute | Holds |
|---|---|
| `aigw.content.input` | The request body as the program sent it |
| `aigw.content.output` | The answer as the program received it, a stream as one list of its texts when it is redacted |
| `gen_ai.system_instructions` | The instructions before the conversation, as a JSON list of parts |
| `gen_ai.input.messages` | The conversation, as a JSON list of messages with `role` and `parts` |
| `gen_ai.output.messages` | The answer, as a JSON list with one message of the role `assistant` and its `finish_reason` |
| `gen_ai.response.id` | The ID the provider gave the answer |
| `gen_ai.response.finish_reasons` | Why the model stopped: `stop`, `length`, `tool_call` or `content_filter`. Missing for an answer that broke off |

A part has a `type`: `text`, `reasoning`, `tool_call` with `id`, `name` and `arguments`, `tool_call_response` with `id` and `response`, `server_tool_call` for a web search the provider ran, and `blob` or `uri` with a `modality` for a file, whose bytes are left out.
The results of tools are messages of the role `tool`.
The three lists are not written for a body the gateway's translator can't read, and `aigw.content.*` then still holds it.

## Environment variables

| Variable | Used by | Meaning |
|---|---|---|
| `AIGW_CONFIG` | every command | The configuration: a path, or `gs://bucket/object#generation`. The flag `--config` wins |
| `AIGW_GATEWAY` | `login`, `setup`, `status`, `models get` | The address of the gateway. An address on the command line or `--gateway` wins |
| `AIGW_ADMIN_URL` | `usage`, `mcp`, `shadow`, `users`, `groups` | The address of the admin role. The flag `--address` wins. Without both, the commands use the one `aigw login <gateway>` remembered |
| `AIGW_TOKEN` | `usage`, `mcp`, `shadow`, `users`, `groups` | A token for pipelines. Without it, the commands use the session of `aigw login` |
| `AIGW_API_KEY`, `AIGW_CLAUDE_API_KEY` | set by `run` | `aigw run` puts a fresh token into both for the program it starts. Kilo Code and Zed read them |
| `AIGW_LOGIN_ISSUER`, `AIGW_LOGIN_CLIENT_ID`, `AIGW_LOGIN_TOKEN` | `login` | The same as the flags `--issuer`, `--client-id` and `--token` |
| `AIGW_LOGIN_CLIENT_SECRET` | `login` | For an issuer that demands a client secret from the command line |
| `CLAUDE_CONFIG_DIR`, `CODEX_HOME` | `setup` | Where Claude Code and Codex keep their settings, if not in `~/.claude` and `~/.codex` |
| `XDG_STATE_HOME` | `login`, `token`, `logout` | Where the session file lies on a machine without a keychain: `$XDG_STATE_HOME/aigw/session.json`, else `~/.local/state/aigw/session.json` |
| `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` | `setup`, `usage get` | Where `aigw/setup.json` and `aigw/statusline.json` lie on Linux, if not in `~/.config` and `~/.cache` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `serve`, `worker`, `admin` | Where traces and metrics go: `host:port`, which means TLS, or an address with `http://` for plain text or `https://` for TLS in front. `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` sends the metrics elsewhere |
| `OTEL_EXPORTER_OTLP_INSECURE` | `serve`, `worker`, `admin` | `true` for a collector without TLS, when the endpoint is written as `host:port`. A scheme in the endpoint wins |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `serve`, `worker`, `admin` | `grpc` or `http/protobuf`. Not set, the signals go over gRPC, and over HTTP to port 4318 |
| `OTEL_SERVICE_NAME` | `serve`, `worker`, `admin` | The name the signals carry. The dashboard expects one that starts with `aigw` |
| `OTEL_LOGS_EXPORTER` | `serve`, `worker`, `admin` | `otlp` also sends the logs to that endpoint. Not set, they only go to stderr. The logs name who asked for which model, and never hold a prompt or an answer |
| `OTEL_METRIC_EXPORT_INTERVAL` | `serve`, `worker`, `admin` | Milliseconds between two sends of the metrics. 15000 if not set |

The configuration can contain `${NAME}` and `${NAME:-default}` for any other variable, and a variable named after a key overrides it.
[The configuration reference](configuration.md#rules-for-the-whole-file) has both rules.

## Ports

Each role listens on one port, which `server.listen`, `worker.listen` and `admin.listen` change.
`/healthz` says that the process runs, and `/readyz` that it can take requests.
A replica that shuts down answers `/readyz` with an error first and keeps serving for `server.drainDelay`, so that the load balancer stops sending before the listener closes.
During that time it sends `Connection: close` with every answer, so no load balancer reuses a connection that is about to be closed.
Without it, a request sent on such a connection in the moment the replica stops ends as a 502 at the load balancer, which can't tell whether the request arrived.

| Role | Port |
|---|---|
| `serve` | 8080 |
| `worker` | 8081 |
| `admin` | 8082 |
