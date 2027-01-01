---
title: Watch the gateway
icon: mdi:chart-timeline-variant
---

The gateway sends metrics, traces and logs over OpenTelemetry, serves the same metrics to Prometheus, and prints a Grafana dashboard that matches them.
This guide connects the three and shows how to get from a number on the dashboard to one request.

You need a collector that takes OTLP over gRPC or a Prometheus that can reach each replica, a Grafana with data sources for Prometheus, Loki and Tempo, and `aigw` on your machine.

## Send the signals somewhere

Set these on `serve`, `worker` and `admin`:

```bash
OTEL_EXPORTER_OTLP_ENDPOINT=collector.example.com:4317   # gRPC
OTEL_LOGS_EXPORTER=otlp                                  # only if the logs should leave too
OTEL_SERVICE_NAME=aigw
```

Traces and metrics go to the endpoint as soon as it is set.
Logs are a choice of their own, because they name who asked for which model: without `OTEL_LOGS_EXPORTER=otlp` they only go to stderr, as JSON, one line per event.
An endpoint without a scheme uses TLS unless `OTEL_EXPORTER_OTLP_INSECURE=true`; write `http://` or `https://` in front to say it in the address.
All three signals read the endpoint the same way, and go over HTTP in place of gRPC when its port is 4318 or `OTEL_EXPORTER_OTLP_PROTOCOL` is `http/protobuf`.

When a signal can't be sent, the log has one line with the level `warn` and the message `telemetry could not be sent` for each kind of failure, and no line for every batch after it.
Look for it when a dashboard stays empty: a collector without TLS behind an endpoint that asks for TLS is the usual cause.

Prometheus can scrape `/metrics` on each role's port instead.
It has to ask the process itself: a request with `X-Forwarded-For` or `Forwarded`, which load balancers add, and one for the gateway's public name get a 404, because the metrics name models and costs and need no sign-in.
`serve` and `admin` answer that path only for requests that don't come through their public host name, so it never shows on the internet.
[Metrics and settings](../../reference/metrics-and-settings.md) lists every metric with its labels.

None of the three signals carries a prompt or an answer in the default setting.
[What is logged and what never is](../../understanding/data.md) has the details.

## Send prompts to a backend that shows conversations

Do this only if the people who use the gateway know that their prompts are read: it puts every prompt and every answer into your traces.
[Content in traces is a setting](../../understanding/data.md#content-in-traces-is-a-setting) says what that means and what is left out.

1. Set `telemetry.content` in the configuration to `full`, or to `redacted` to have secrets, e-mail addresses, phone numbers and the person's own names removed first.

   ```yaml
   telemetry: { content: full }
   ```

1. Start the gateway again.
   The span of each request now has the conversation in `gen_ai.input.messages`, `gen_ai.output.messages` and `gen_ai.system_instructions`, next to `gen_ai.provider.name`, `gen_ai.request.model`, `gen_ai.conversation.id` and the token counts it always had.

1. Tell the backend to take the spans, if it asks for that.
   Grafana Cloud Agent Observability reads only spans that opt in with `agento11y.record=true`, which is a resource attribute you set on the `serve` role:

   ```bash
   OTEL_RESOURCE_ATTRIBUTES=agento11y.record=true
   ```

   The gateway sets no attribute of a vendor by itself.

1. Make sure nothing between the gateway and the backend shortens attributes.
   A collector or a trace store with a limit on the length of an attribute cuts the JSON in the middle, and the backend then shows no conversation.

1. Send one request and look for it in the backend under the program's name, which is in `gen_ai.agent.name`.

## Get the dashboard

```bash
aigw dashboard get > aigw-gateway.json
```

Import the file in Grafana under **Dashboards**, **New**, **Import**, or provision it from a directory, and pick the three data sources at its top: one for Prometheus, one for Loki and one for Tempo.
The dashboard belongs to the version of `aigw` that printed it, since its panels ask for the metrics that version exports.
Print it again after an upgrade.

The repository holds the same file as `deploy/dashboards/aigw-gateway.json`.
Don't edit it there: the panels are described in `pkg/dashboard`, and `mise run dashboards` writes the file again.

Its rows, top to bottom:

| Row | Answers |
|---|---|
| Now | Is it working: requests, share answered, first byte, added time, streams in flight, spend, tokens, failovers |
| Traffic | Who sends what: requests by model, by program and by provider, and the statuses |
| Latency | Where the time goes: first byte and whole answer by model and provider, and what the gateway adds |
| Tokens and spend | What it costs: spend by model, program and provider, tokens by kind, the share of input that came from the cache |
| Providers and failover | Which provider hurts: failed calls by kind, failovers, quota in use, the proofs of zero data retention |
| Refusals | What the gateway turned away, by reason |
| Workers and budgets | Whether usage reaches the database, and the total spend against its alert levels |
| Logs and traces | Warnings and errors, the slowest requests, and every request as a log line |

The last row needs the logs, so it stays empty without `OTEL_LOGS_EXPORTER=otlp`.
The filters at the top narrow every panel to a model, an upstream or a program.

## Go from a number to a request

A spike in **Failed calls by provider and kind** tells you which upstream and which kind of error.
The log has a line `upstream failed` for each of those calls, with the gateway's request ID and the provider's own:

```text
{service_name=~"aigw.*"} |= "upstream failed" | json | upstream="bedrock"
```

Every request also has one summary line with the message `request`, and that line links to its trace.
The trace shows the time before the provider was called (`state start`), each attempt at an upstream (`upstream <name>`), and the settlement.

Going the other way, a user gives you the `X-Aigw-Request-Id` of a failed answer:

```text
{service_name=~"aigw.*"} |= "019b76da-a800-79dd-84e4-61268c8034f5"
```

That finds the request on every replica at once.
For the questions metrics can't answer, such as what one person spent, use `aigw usage get` or the web UI; no metric has a label for a user.

## Combine the replicas correctly

- Counters of `serve` add up across replicas, so use `sum`.
- Gauges of `worker` describe shared state that every worker reads, so use `max`. Two workers that each report 100 waiting events mean 100 events.
- Over OTLP, each replica names itself in `service.instance.id`, and the metrics leave every 15 seconds. `OTEL_METRIC_EXPORT_INTERVAL` changes that, in milliseconds.

## Try it on your laptop

The [local stack](../develop/local-stack.md#watch-the-traffic) starts Grafana with Prometheus, Loki and Tempo in one container and opens on this dashboard, at `http://localhost:3001`, without a sign-in.
It is the quickest way to see what a panel shows before you build an alert on it.

## Alert on it

`deploy/terraform/modules/monitoring` creates the alerts for Cloud Monitoring, and [Respond to an alert or an outage](respond.md#react-to-an-alert) says what to do when one fires.
With another monitoring system, start with these four:

| Alert when | Because |
|---|---|
| `max(aigw_events_oldest_seconds) > 300` | Usage is not reaching the database |
| `aigw_proof_valid == 0` for an upstream that serves a model under `retention: none` | That model is about to stop, or has |
| `increase(aigw_policy_errors_total[5m]) > 0` | Requests are refused because a policy can't be evaluated |
| `aigw_document_invalid == 1` | A new limits file or policy bundle was rejected and the old one is still active |

## Check that it works

1. Send a request through the gateway.
1. Within a minute the panel **Requests** in the row **Now** counts it.
1. Search the logs for its `X-Aigw-Request-Id`, as in [Go from a number to a request](#go-from-a-number-to-a-request). The summary line links to a trace with the spans `state start` and `upstream <name>`.
