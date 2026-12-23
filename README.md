# ai-gateway

One address between your coding agents and your model providers.
People sign in with their company account instead of an API key, and one configuration file decides which models they may use, what they may spend, and which provider may see their data.

It is one Go binary, `aigw`, built for teams that run Claude Code, Codex and other coding agents against more than one provider.
It replaces a LiteLLM proxy: clients keep their model names, paths and model lists, and [the migration guide](docs/guides/migrate-from-litellm.md) says what they lose.

What differs, for the job of serving coding agents:

| | A LiteLLM proxy | ai-gateway |
|---|---|---|
| Who a request belongs to | By default a virtual key that somebody creates, hands out and rotates | The person's own sign-in at your OIDC identity provider. There is no key to leak, and groups from the token or from SCIM decide about models and budgets |
| A session when its provider fails | The next provider refuses the encrypted reasoning of the first, and the session ends | The gateway converts what the next provider can't read, and the session goes on |
| A model that must not be stored | Nothing checks what the provider keeps | Called only while the provider's own API confirms zero data retention. Without the proof the prompt isn't sent |
| "Why did my request go there?" | The logs | `aigw usage explain <request ID>` and the web UI list every provider of the route with the reason it was called or left out, and the same for a request that was refused |
| What inference depends on | With virtual keys, the database that holds them | Of its own stores, Valkey only. The role that serves requests has no database login, and goes on for five minutes without Valkey |
| A model at two providers | A deployment per provider, and more where one client needs a parameter dropped | One entry per model with its providers in order, and a quota that fills the first provider before the second |

It also has budgets per person by hour, day, week, month or session, four API formats (Anthropic Messages, OpenAI Responses, Chat Completions and System One) with translation between the first three, so that Codex can use Claude and Claude Code can use GPT, and a web UI in which everyone sees their own spend and sessions.

LiteLLM changes quickly, so check its documentation for what it does today.
It is ahead where it counts for other jobs: it talks to far more providers, it has a response cache and integrations this gateway doesn't have, and it has years of real traffic behind it.
This gateway has almost none: **of the real providers, Anthropic's own API has answered through it on a developer's machine, and Amazon Bedrock and Azure Foundry in one trial with Claude Code, Codex and OpenCode.**
That trial found requests that both refused. They are fixed and tested against the mock provider, and the fixes haven't met the two providers again.
The clients for Vercel AI Gateway and Oracle Cloud follow their documentation and have met neither.
[The plan](docs/plan.md#what-is-proven-so-far) lists what is proven and what is open.

## Try it

You need Docker and [mise](https://mise.jdx.dev).
The first start builds the image, which takes a few minutes; after that the four commands take less than one.

```bash
mise install
mise run dev:up
TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
curl localhost:8080/v1/messages -H "Authorization: Bearer $TOKEN" \
  -d '{"model":"claude-sonnet-5-5","max_tokens":100,"messages":[{"role":"user","content":"Hi"}]}'
```

`mise run dev:up` ends with a line that says whether requests cost money.
On a fresh clone it is this one, and the answer to the `curl` comes from a mock provider:

```text
MOCK ONLY: no real provider has a key, so no request is billed.
```

If it says `REAL PROVIDERS` instead, a file `deploy/.env` or your shell holds a provider key, and the same requests are billed.
The web UI is at `http://localhost:8080/ui/`, on the same address as the API.
To use Claude Code through it:

```bash
ANTHROPIC_BASE_URL=http://localhost:8080 ANTHROPIC_AUTH_TOKEN=$TOKEN claude
```

[The quickstart](docs/getting-started/quickstart.md) walks through the same steps with the output you should see.

## Documentation

The pages below are also a website: <https://aigw.specht-labs.de>.

| If you want to | Read |
|---|---|
| Run it on your laptop | [Quickstart](docs/getting-started/quickstart.md), then [The local stack](docs/local-development.md) |
| Connect a coding agent | [Connect your coding agents](docs/getting-started/connect-a-client.md) |
| Write a configuration | [Write the configuration](docs/guides/configure.md) and the [configuration reference](docs/reference/configuration.md) |
| Deploy and operate it | [Deploy on Google Cloud](docs/guides/deploy-google-cloud.md), [Roll out a new version](docs/guides/rollout.md), [Operate the gateway](docs/guides/operate.md), [Watch the gateway](docs/guides/observe.md) |
| Take it to real users | [Go live](docs/guides/go-live.md), the steps in order, with the ones nobody has done yet, and [a trial beside the gateway you run today](docs/guides/trial-beside-a-gateway.md) |
| Let your identity provider send users and groups | [Provision users and groups with Entra](docs/guides/provision-users-and-groups.md) |
| Find out why a request failed | [Troubleshooting](docs/guides/troubleshooting.md) |
| Replace LiteLLM | [Move over from LiteLLM](docs/guides/migrate-from-litellm.md) |
| Understand how it works | [How a request travels](docs/understanding/request-path.md), [budgets](docs/understanding/budgets.md), [failover](docs/understanding/failover.md), [what is logged](docs/understanding/data.md) |
| Look something up | [Commands](docs/reference/commands.md), [API](docs/reference/api.md), [metrics and settings](docs/reference/metrics-and-settings.md) |

## Work on it

| Command | Does |
|---|---|
| `mise run check` | Everything CI checks, except the end-to-end tests |
| `mise run e2e` | End-to-end tests against the running stack, which kill and scale its containers |
| `mise run dev:logs` | Follows the gateways and the workers |
| `mise run dev:down` | Stops the stack and deletes its data |

[CONTRIBUTING.md](CONTRIBUTING.md) describes how to send a change, and the conventions are in `.claude/rules/`.
