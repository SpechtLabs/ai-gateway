# Changelog

## [0.1.1](https://github.com/SpechtLabs/ai-gateway/compare/v0.1.0...v0.1.1) (2027-01-01)


### Features

* a sign-in to the web UI makes the person a user ([7e6a67c](https://github.com/SpechtLabs/ai-gateway/commit/7e6a67cada006730c4039905b82751f9fe7149bc))
* the conversation on the request span, in the GenAI conventions ([eac9274](https://github.com/SpechtLabs/ai-gateway/commit/eac9274dc17f7495ec5aabec71e0237c9bd2aad8))


### Bug Fixes

* **deps:** update ginkgo to v2.40.3 ([#37](https://github.com/SpechtLabs/ai-gateway/issues/37)) ([a9b5b40](https://github.com/SpechtLabs/ai-gateway/commit/a9b5b4004163f456437e724383d624953d1c1cdf))
* **deps:** update ginkgo to v2.40.4 ([#42](https://github.com/SpechtLabs/ai-gateway/issues/42)) ([8f6029d](https://github.com/SpechtLabs/ai-gateway/commit/8f6029d7a43d0c2a93ecde3d33fd6487353ca9d0))
* **deps:** update ginkgo to v2.40.5 ([#50](https://github.com/SpechtLabs/ai-gateway/issues/50)) ([3b0923a](https://github.com/SpechtLabs/ai-gateway/commit/3b0923a30599837bebdaf1680939ddd7872aedcd))
* **deps:** update ginkgo to v2.41.0 ([#52](https://github.com/SpechtLabs/ai-gateway/issues/52)) ([294b9af](https://github.com/SpechtLabs/ai-gateway/commit/294b9af18a1f7445578d6f9e70c24fb16919834e))
* **deps:** update go modules ([#51](https://github.com/SpechtLabs/ai-gateway/issues/51)) ([144437c](https://github.com/SpechtLabs/ai-gateway/commit/144437c246b0d9d66cb16e98307ebc96ed222e09))
* **deps:** update module github.com/jackc/pgx/v5 to v5.14.0 ([#34](https://github.com/SpechtLabs/ai-gateway/issues/34)) ([3bab12a](https://github.com/SpechtLabs/ai-gateway/commit/3bab12afe80e244a5debe18cabe212a1eec8d360))
* **deps:** update module github.com/jackc/pgx/v5 to v5.14.1 ([#49](https://github.com/SpechtLabs/ai-gateway/issues/49)) ([ca8586d](https://github.com/SpechtLabs/ai-gateway/commit/ca8586dd97ad8f26482c61f5ed057378e0681ac3))
* **deps:** update module github.com/onsi/gomega to v1.47.5 ([#38](https://github.com/SpechtLabs/ai-gateway/issues/38)) ([63ede02](https://github.com/SpechtLabs/ai-gateway/commit/63ede02696c84b519c2b1e15e8c35d6dee693948))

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
