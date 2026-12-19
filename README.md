# ai-gateway

One endpoint for many AI providers, with company sign-in instead of API keys, model access by group, and rules about which provider may see which data.

It speaks the Anthropic Messages, OpenAI Responses, Chat Completions and System One APIs, and translates between the first three.
Behind it are Anthropic, Amazon Bedrock, Azure Foundry, Vercel AI Gateway and Oracle Cloud.
A web UI shows everyone what they spent.

**No real provider has been tested yet.**
Everything runs against a mock provider, and the clients for the real ones follow their documentation.
[The plan](docs/plan.md#milestones) lists what is left.

## Try it

You need Docker and [mise](https://mise.jdx.dev).

```bash
mise install
mise run dev:up
TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
ANTHROPIC_BASE_URL=http://localhost:8080 ANTHROPIC_AUTH_TOKEN=$TOKEN claude
```

The mock answers every prompt with the same sentence, so this costs nothing.
The web UI is at `http://localhost:8080/ui/`, on the same address as the API; the group `admin` shows all of it.
[Local development](docs/local-development.md) explains how to sign in through tsidp, add real providers and try the other features.

## Work on it

| Command | Does |
|---|---|
| `mise run check` | Everything CI checks, except the end-to-end tests |
| `mise run e2e` | End-to-end tests against the running stack, which kill and scale its containers |
| `mise run dev:logs` | Follows the gateways and the workers |
| `mise run dev:down` | Stops the stack and deletes its data |

The conventions are in `.claude/rules/`.
