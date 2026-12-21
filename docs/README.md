---
pageLayout: home
title: ai-gateway
externalLinkIcon: false

config:
  - type: doc-hero
    hero:
      name: ai-gateway
      text: One address between coding agents and model providers
      tagline: People sign in with their company account instead of an API key. One file decides which models they may use, what they may spend, and which provider may see their data.
      image: /images/specht.png
      actions:
        - text: Quickstart
          link: /getting-started/quickstart.html
          theme: brand
          icon: mdi:rocket-launch
        - text: Connect your coding agents
          link: /getting-started/connect-a-client.html
          theme: alt
          icon: mdi:connection
        - text: How it works
          link: /understanding/request-path.html
          theme: alt
          icon: mdi:lightbulb

  - type: features
    title: What it is for
    features:
      - title: No API keys
        icon: mdi:key-remove
        details: Every request carries a token from your identity provider. Groups in the token decide about models and budgets.
        link: /getting-started/connect-a-client.html
      - title: Budgets per person
        icon: mdi:cash-clock
        details: Limits by hour, day, week, month or session, for all models or for one. A request over the limit is refused before it costs anything.
        link: /understanding/budgets.html
      - title: Failover for running sessions
        icon: mdi:swap-horizontal
        details: Encrypted reasoning can't move between providers. The gateway converts what the next provider can't read, so the session goes on.
        link: /understanding/failover.html
      - title: Proof before prompts
        icon: mdi:shield-check
        details: A model that needs zero data retention is only called while the provider's own API confirms it. Without proof, nothing is sent.
        link: /understanding/data.html
      - title: A drop-in for LiteLLM
        icon: mdi:swap-horizontal-bold
        details: The same model names, paths and model lists. Clients get a new address and keep everything else.
        link: /guides/migrate-from-litellm.html
      - title: Answers during an incident
        icon: mdi:stethoscope
        details: Every refusal says what to do, in the client's own error format. The troubleshooting page lists each one by status and message.
        link: /guides/troubleshooting.html

  - type: custom
---

## Running in four commands

The whole gateway starts on a laptop: three replicas behind a load balancer, workers, Valkey, Postgres, Grafana, and a mock provider that answers for free.
You need Docker and [mise](https://mise.jdx.dev).

```bash
mise install
mise run dev:up
TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
ANTHROPIC_BASE_URL=http://localhost:8080 ANTHROPIC_AUTH_TOKEN=$TOKEN claude
```

[The quickstart](getting-started/quickstart.md) explains each step and shows the output to expect.

## Where to go

| You are | Start with |
|---|---|
| Someone who was given a gateway address | [Connect your coding agents](getting-started/connect-a-client.md) |
| Evaluating the gateway | [Quickstart](getting-started/quickstart.md), then [How a request travels](understanding/request-path.md) |
| Setting it up for a team | [Write the configuration](guides/configure.md), then [Deploy on Google Cloud](guides/deploy-google-cloud.md) |
| Running LiteLLM today | [Move over from LiteLLM](guides/migrate-from-litellm.md), then [Run a trial beside your gateway](guides/trial-beside-a-gateway.md) and [Go live](guides/go-live.md) |
| Managing who gets in | [Users and groups](understanding/users-and-groups.md), then [Provision users and groups with Entra](guides/provision-users-and-groups.md) |
| On call | [Troubleshooting](guides/troubleshooting.md), with [why a request went to another provider or was refused](guides/troubleshooting.md#why-did-my-request-go-to-another-provider), and [Operate the gateway](guides/operate.md) |

::: warning Tested against a mock provider only
No request has been tested against a real provider account yet.
[The plan](plan.md#what-is-proven-so-far) lists what is proven and what is open.
:::
