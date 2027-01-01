# Changelog

## [0.1.4](https://github.com/SpechtLabs/ai-gateway/compare/v0.1.3...v0.1.4) (2027-01-01)

### New

- Sign in to Anthropic without an API key from a Kubernetes cluster, a SPIFFE trust domain or a mounted token file. An upstream of the type `anthropic` takes `workloadIdentity` in place of `apiKey`, and Anthropic trades the gateway's identity token for a token that works for minutes. Before, this only worked with a Google service account, through a reference that no page described. [Docs](https://aigw.specht-labs.de/guides/deploy/anthropic-workload-identity.html)
  - `identity: kubernetes` asks the cluster for a new token of the pod's service account at every sign-in. Give that service account a Role with `create` on `serviceaccounts/token`.
  - `identity: spiffe` asks the SPIFFE Workload API, with the socket from `SPIFFE_ENDPOINT_SOCKET`.

### Fixed

- Refuse an Anthropic upstream that has `clientID` and no `apiKey`. `aigw config validate` used to accept it and the reference described it, but the gateway then started without a login for that upstream. Use `workloadIdentity`.

## [0.1.3](https://github.com/SpechtLabs/ai-gateway/compare/v0.1.2...v0.1.3) (2027-01-01)

### Fixed

- Decide with the current rules right after a start. A gateway that runs as one process (`aigw all`) used to decide with the previously published policies and limits for up to a minute after a rollout, because the pod it replaced could publish its old files once more. It now reads its own files before it answers, and ignores any other published version. [Docs](https://aigw.specht-labs.de/guides/policies/publish.html)
  - `aigw all` no longer starts when its policies or its limits file don't compile. Check a tree with `aigw policy check` before a rollout.
  - With separate `serve` and `worker` roles, replace the workers first and wait a minute before the rest, as the rollout guide now says.

## [0.1.2](https://github.com/SpechtLabs/ai-gateway/compare/v0.1.1...v0.1.2) (2027-01-01)

### New

- Let a server sign in with a key of its own: an issuer in `auth.issuers` can carry its public keys in the configuration (`keys`), for a machine that signs its own short-lived JWTs and has no identity provider near it. The gateway holds no secret for such a caller, fetches nothing, and removing the key revokes it. `maxTokenAge` is required for these issuers, at most one hour. [Docs](https://aigw.specht-labs.de/guides/use/own-key.html)

### Fixed

- Send traces and logs to an `OTEL_EXPORTER_OTLP_ENDPOINT` that has `http://` or `https://` in front. Before, only metrics arrived at such an address, and traces went nowhere without an error. A failed export now shows as one warning in the log, with advice. [Docs](https://aigw.specht-labs.de/guides/operate/observe.html)
  - An address without a scheme on a port other than 4317 or 4318 used to export no traces. It now uses gRPC.

## [0.1.1](https://github.com/SpechtLabs/ai-gateway/compare/v0.1.0...v0.1.1) (2027-01-01)

### New

- Record prompts and answers on the request span in the OpenTelemetry GenAI conventions: with `telemetry.content: redacted` or `full`, the span carries `gen_ai.input.messages`, `gen_ai.output.messages` and `gen_ai.system_instructions`, so a backend such as Grafana Cloud Agent Observability shows each conversation. Every request span also names its provider and its client in `gen_ai.provider.name` and `gen_ai.agent.name`. With `telemetry.content: none`, the default, nothing of a prompt is read. [Docs](https://aigw.specht-labs.de/guides/operate/observe.html)
- List a person as a user from their first sign-in to the web UI, and not only from their first request. A gateway whose identity provider sends nobody by SCIM now shows everyone who ever signed in, with the name and groups of their token. [Docs](https://aigw.specht-labs.de/understanding/users-and-groups.html)
  - The database gets one migration. With `store.postgres.migrate: job`, run `aigw migrate` before the rollout as usual.

## 0.1.0 (2026-12-27)

### New

- Serve Claude Code, Codex, OpenCode, Kilo Code, Pi and Zed from one address. `aigw login` signs a person in with your OIDC identity provider and `aigw setup` writes the configuration of their coding agents. There are no API keys. [Docs](https://aigw.specht-labs.de/guides/use/connect.html)
- Reach Anthropic, Amazon Bedrock, Azure AI Foundry, Vercel AI Gateway and Oracle Cloud through Anthropic Messages, OpenAI Responses, Chat Completions and System One. The gateway translates between the first three, so every agent can use every model. [Docs](https://aigw.specht-labs.de/reference/compatibility.html)
- Decide who may use which models and MCP servers with rules, from the groups in a person's token or from SCIM 2.0. Every rule names its reason, and nobody gets anything without one. [Docs](https://aigw.specht-labs.de/understanding/users-and-groups.html)
- Set budgets per person or group by hour, day, week, month or session. A request over the limit is refused before it costs anything, and the message says when the budget starts again. [Docs](https://aigw.specht-labs.de/understanding/budgets.html)
- Keep a coding session alive when its provider fails or runs out of quota. The gateway moves the session to the next provider and converts what that provider can't read, encrypted reasoning included. A quota can fill one provider before the next. [Docs](https://aigw.specht-labs.de/understanding/failover.html)
- Mark a model as one that must not be stored. The gateway calls a provider for it only while the provider's own API confirms zero data retention. [Docs](https://aigw.specht-labs.de/understanding/data.html)
- Ask the next model of the client's `fallbacks` list when a model declines to answer, on providers that have no fallback of their own.
- See why a request went where it went with `aigw usage explain <request ID>` and in the web UI, for served and refused requests alike. Both name the rule that gave access and the rule that chose the providers. [Docs](https://aigw.specht-labs.de/guides/operate/troubleshooting.html)
- Use the web UI at `/ui/` for budgets, sessions with their requests, models, providers, people, groups, grants, configuration and the audit log.
- Put MCP servers behind the gateway's sign-in, over streamable HTTP or SSE. Each person signs in to a server as themselves, agents get only the tools an administrator approved, rules and secret detection apply to every call, and every call is recorded. Four switches stop a session, a person, a server or all of MCP within two seconds. [Docs](https://aigw.specht-labs.de/guides/mcp/add-a-server.html)
- Write the gateway's decisions as rules in Sigil, in one directory of policies: access, where a model runs and in which order of providers, which formats are translated and which parameters are dropped, budget limits, requests, secrets in prompts and the tools of MCP servers. The YAML configuration lists what exists, such as providers, models and budgets. Test the rules with `aigw policy test`, and let `aigw config validate` tell you where rules and configuration disagree. [Docs](https://aigw.specht-labs.de/guides/policies/layout.html)
- Publish a short name for a model, move a name to the next release or retire a model with one rule. The price, budget and access are those of the model that answers, and a running session keeps the model it started with.
- Answer web searches of Claude Code and Codex on providers that have no search.
- Try a new version or configuration on copies of live requests with `aigw shadow`, and read what would differ before anybody is affected. [Docs](https://aigw.specht-labs.de/guides/deploy/rollout.html)
- Watch the gateway with OpenTelemetry metrics, traces and logs, and with the Grafana dashboard from `aigw dashboard get`. Prompts and answers are never logged unless you turn that on. [Docs](https://aigw.specht-labs.de/guides/operate/observe.html)
- Deploy with Docker Compose, the Kubernetes manifests or the Terraform modules for Google Cloud, or run everything in one process with `aigw all`. The role that serves requests needs Valkey only. [Docs](https://aigw.specht-labs.de/guides/deploy/google-cloud.html)
- Move over from a LiteLLM proxy without changing model names, paths or model lists. [Docs](https://aigw.specht-labs.de/guides/deploy/migrate-from-litellm.html)
- Download `aigw` for Linux and macOS with signed checksums, or pull the signed image `ghcr.io/spechtlabs/ai-gateway`.
