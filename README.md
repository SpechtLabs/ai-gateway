# ai-gateway

The gateway between your coding agents and your model providers.
People sign in with their company account, and one configuration file decides which models they may use, what they may spend, and which provider may see their data.

![The overview page: a person's budgets, what they spent, and which models have trouble](docs/.vuepress/public/images/ui/overview.png)

ai-gateway is one Go binary, `aigw`.
It serves Claude Code, Codex, OpenCode and other agents from Anthropic, Amazon Bedrock, Azure AI Foundry, Vercel AI Gateway and Oracle Cloud, and it puts the MCP servers your agents use behind the same sign-in.
It is open source under the Apache 2.0 license.

## What you get

### Sign-in instead of API keys

Every request carries a token from your OIDC identity provider.
There is no key to hand out, rotate or leak.
Groups from the token, or from SCIM, decide which models a person may use and how much they may spend.
`aigw setup` signs a person in and writes the configuration of their coding agent in one step.

### Budgets people can see

Set limits per person or group by hour, day, week, month or session, for all models or for one family.
A request over the limit is refused before it costs anything, with a message that says when the budget starts again.
Everyone sees their own spend, down to the session and the single request.

![The list of sessions, with requests, failures, reused input and cost for each](docs/.vuepress/public/images/ui/sessions.png)

### Sessions that survive a provider outage

A route lists the providers of a model in order.
When the first one fails or runs out of quota, the gateway moves the session to the next and converts what that provider can't read, encrypted reasoning included.
The agent keeps working, and the provider page shows what failed and on whose side.

![The providers page: what failed in the last 24 hours, and whether the gateway, a provider, a rule or the request was the cause](docs/.vuepress/public/images/ui/providers.png)

### Every API format, every model

The gateway speaks Anthropic Messages, OpenAI Responses, Chat Completions and System One, and translates between the first three.
Codex can use Claude, Claude Code can use GPT, and a request in a model's own format is passed on byte for byte.

![The model list with context sizes, prices and the current state of each model](docs/.vuepress/public/images/ui/models.png)

### Zero data retention that is checked

Mark a model as one that must not be stored.
The gateway calls a provider for it only while that provider's own API confirms zero data retention, and sends nothing without the proof.
Prompts and answers are never logged unless you turn that on, and then they are sealed and readable by one role only.

### An answer to "why did my request go there?"

`aigw usage explain <request ID>` and the web UI list every provider of a route with the reason it was called or passed over.
A refused request has the same record.
Errors reach the agent in its own format and say what to do next.

### Rules you can test

The YAML file names what exists, and [Sigil](https://github.com/spechtlabs/sigil) policies decide about it: who gets which model, where it runs, which formats are translated, and what a person may spend.
Every decision names a reason and the line of the rule, `aigw policy test` runs the cases next to the policies, and a changed rule takes effect within about a minute without a new deployment.

### An MCP gateway in the same binary

Put MCP servers behind the gateway and agents reach them at one address, with the same sign-in.
The gateway keeps each person's OAuth tokens sealed, shows agents only the tools an administrator approved, takes secrets out of tool arguments, applies your rules to every call, and records who called what.
Four switches end access within two seconds, for a session, a person, a server or everything.

![The log of tool calls, with a refused call and one that had a secret taken out](docs/.vuepress/public/images/ui/tool-calls.png)

### Built to be operated

- The role that serves requests depends on Valkey alone, has no database login, and goes on for five minutes without Valkey.
- Shadow runs replay live traffic against a new version or configuration and report what would differ, before anyone is affected.
- Metrics, traces and logs leave over OpenTelemetry, and Grafana dashboards are in the repository.
- Terraform for Google Cloud, Kubernetes manifests and a staged rollout script come with it.

## Quick start

You need Docker and [mise](https://mise.jdx.dev).
This starts three replicas behind a load balancer, workers, Valkey, Postgres, Grafana and a mock provider that answers for free.

```bash
git clone https://github.com/SpechtLabs/ai-gateway.git && cd ai-gateway
mise install
mise run dev:up
TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
ANTHROPIC_BASE_URL=http://localhost:8080 ANTHROPIC_AUTH_TOKEN=$TOKEN claude
```

The web UI is at `http://localhost:8080/ui/`, on the same address as the API.
The first start builds the image, which takes a few minutes.
`mise run dev:up` ends with a line that says whether requests are billed: `MOCK ONLY` without provider keys, `REAL PROVIDERS` once `deploy/.env` holds one.

[The quickstart](docs/getting-started/quickstart.md) walks through each step with the output to expect.

## Coming from LiteLLM

The gateway is a drop-in for a LiteLLM proxy.
Clients keep their model names, paths and model lists and get a new address.
[Move over from LiteLLM](docs/guides/deploy/migrate-from-litellm.md) maps every setting, and [a trial beside the gateway you run today](docs/guides/deploy/trial.md) lets you compare both on real traffic first.

| | A LiteLLM proxy | ai-gateway |
|---|---|---|
| Who a request belongs to | A virtual key that somebody creates, hands out and rotates | The person's own sign-in at your identity provider |
| A session when its provider fails | The next provider refuses the encrypted reasoning of the first, and the session ends | The gateway converts what the next provider can't read, and the session goes on |
| A model that must not be stored | Nothing checks what the provider keeps | Called only while the provider's API confirms zero data retention |
| Why a request went where it went | The logs | `aigw usage explain` and the web UI, for served and refused requests alike |
| What inference depends on | The database that holds the keys | Valkey, and nothing for five minutes without it |
| A model at two providers | A deployment per provider | One entry with its providers in order, and a quota that fills the first before the second |
| MCP servers | A separate set of keys and permissions | The same sign-in, groups, rules and audit log as the models |

LiteLLM reaches more providers and has a response cache.
If you need one of those, check [what the gateway supports](docs/reference/compatibility.md) first.

## Documentation

The documentation is at <https://aigw.specht-labs.de>, and in this repository under `docs/`.

| If you want to | Read |
|---|---|
| Learn what it is | [What ai-gateway is](docs/getting-started/overview.md) and the [design goals](docs/understanding/design-goals.md) |
| Run it on your laptop | [Run it on your laptop](docs/getting-started/quickstart.md), then [your first configuration](docs/getting-started/first-configuration.md) and [your first rule](docs/getting-started/first-rule.md) |
| Connect a coding agent | [Connect your coding agents](docs/guides/use/connect.md) |
| Configure it | [Add providers and models](docs/guides/configure/providers-and-models.md) and the [configuration reference](docs/reference/configuration.md) |
| Write rules | [Lay out the policy tree](docs/guides/policies/layout.md) and the [policy reference](docs/reference/policies/index.md) |
| Add MCP servers | [Add an MCP server](docs/guides/mcp/add-a-server.md) |
| Deploy it | [Deploy on Google Cloud](docs/guides/deploy/google-cloud.md), [Roll out a new version](docs/guides/deploy/rollout.md), [Go live](docs/guides/deploy/go-live.md) |
| Operate it | [Watch the gateway](docs/guides/operate/observe.md), [Respond to an alert or an outage](docs/guides/operate/respond.md), [Troubleshooting](docs/guides/operate/troubleshooting.md) |
| Understand how it works | [The parts](docs/understanding/architecture.md), [how a request travels](docs/understanding/request-path.md), [rules and inventory](docs/understanding/policies.md), [failover](docs/understanding/failover.md), [what is logged](docs/understanding/data.md) |
| Look something up | [Commands](docs/reference/commands.md), [API](docs/reference/api.md), [error codes](docs/reference/errors.md), [compatibility](docs/reference/compatibility.md) |
| See what comes next | [Roadmap](https://aigw.specht-labs.de/project/roadmap.html), built from [`docs/roadmap.yml`](docs/roadmap.yml) |

## Contributing

`mise run check` runs everything CI checks except the end-to-end tests, and `mise run e2e` runs those against the local stack.
[CONTRIBUTING.md](CONTRIBUTING.md) describes how to send a change, and [SECURITY.md](SECURITY.md) how to report a vulnerability.

## License

Apache 2.0, see [LICENSE](LICENSE).
