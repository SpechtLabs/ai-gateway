---
title: Compatibility
icon: mdi:check-decagram
---

This page lists what the gateway works with: coding agents, API formats, model providers, identity providers, MCP clients and servers, and the platforms it runs on.

Each entry has one of two levels.

| Level | What it means |
|---|---|
| Verified | Run against the real program or service, and covered by the test suite |
| Conformance-tested | Built to the vendor's published API and tested in CI against a simulator of it, with requests and answers taken from the vendor's documentation |

If you run a conformance-tested entry against the real service and something differs, [open an issue](https://github.com/SpechtLabs/ai-gateway/issues) with the request ID.
`aigw usage explain <request ID>` prints what the gateway sent and what came back.

## Coding agents

`aigw setup` writes the configuration of each of these, and [What setup writes](client-setup.md) shows what it writes.

| Program | Level | Notes |
|---|---|---|
| Claude Code | Verified | Every model, Claude through Messages and GPT through translation |
| Codex | Verified | Every model, tool search and compaction included |
| OpenCode | Verified | Every model |
| Kilo Code | Conformance-tested | |
| Pi | Conformance-tested | |
| Zed | Conformance-tested | |

Any other program that speaks one of the API formats below works with a token from `aigw token`.
[Other programs](../guides/use/connect.md) has the settings.

## API formats

| Format | Path | Translated to |
|---|---|---|
| Anthropic Messages | `/v1/messages` | Responses, Chat Completions |
| OpenAI Responses | `/v1/responses` | Messages, Chat Completions |
| OpenAI Chat Completions | `/v1/chat/completions` | Messages, Responses |
| System One | `/v1/systemone` | Not translated |

A request in the format its model speaks is passed on byte for byte.

## Model providers

| Provider | `type` | Level | Signs in with |
|---|---|---|---|
| Anthropic API | `anthropic` | Verified | An API key from the secret store |
| Amazon Bedrock | `bedrock` | Verified | Workload identity, no stored key |
| Azure AI Foundry | `foundry` | Verified | Workload identity, no stored key |
| Vercel AI Gateway | `vercel` | Conformance-tested | An API key from the secret store |
| Oracle Cloud Generative AI | `oracle` | Conformance-tested | A signing key from the secret store |

Server-side features differ between providers, and the gateway makes up for the difference where it can.
[Failover](../understanding/failover.md) describes what is converted when a session moves, [web search](../understanding/web-search.md) what happens to search on providers that have none, and [Translating between API formats](../understanding/translation.md) what a translation keeps.

## Identity providers

The gateway accepts tokens of any OIDC issuer that publishes its keys, and several issuers at once.

| Function | Level |
|---|---|
| Sign-in with an OIDC token, in the browser or by device code | Verified with Microsoft Entra ID |
| Users and groups by SCIM 2.0 | Conformance-tested with the request bodies of Microsoft's documentation and of RFC 7643 and RFC 7644 |
| SCIM sign-in without a stored secret, by workload identity federation | Conformance-tested |

## MCP

| | Level | Notes |
|---|---|---|
| Clients of the revisions 2025-03-26 to 2025-11-25, with sessions | Verified with OpenCode | |
| Clients of the revision 2026-07-28, without sessions | Verified with Claude Code | |
| Servers over streamable HTTP | Verified | |
| Servers over the older SSE transport | Conformance-tested | `transport: sse` |
| A person's own sign-in at a server, with OAuth | Conformance-tested | `auth: user` |
| A signed or exchanged token that tells a server who calls | Conformance-tested | `auth: signed`, `auth: exchange` |
| Programs that sign in to the gateway by themselves, with OAuth | Conformance-tested | Off by default, `mcp.clients.signIn` |

Servers over stdio are not supported: the gateway reaches servers over the network only.

## Platforms

| Where | What comes with the repository | Level |
|---|---|---|
| Docker Compose | The whole stack with three replicas, used by the end-to-end suite | Verified |
| One process, `aigw all` | For a small deployment or a laptop | Verified |
| Kubernetes | Manifests under `deploy/kubernetes`, with a variant for GKE | Conformance-tested |
| Google Cloud | Terraform under `deploy/terraform` and the staged rollout for Cloud Run | Conformance-tested |

The gateway is tested with Valkey 9 and Postgres 19, which the local stack and the test suite run.
The oldest versions it is tested with are Redis 7.2, Valkey 8 and Postgres 17; `mise run test:minimum` runs the tests of the shared state and the database against Redis 7.2 and Postgres 17.
Only the `admin` and `worker` roles need Postgres.

## What the gateway does not do

- It has no response cache. Prompt caching at the provider works, and the gateway can set the cache points.
- It has no virtual API keys. Every request carries a token of your identity provider.
- It serves the five providers above, which is fewer than LiteLLM reaches.
