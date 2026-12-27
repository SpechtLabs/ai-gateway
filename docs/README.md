---
pageLayout: home
title: ai-gateway
externalLinkIcon: false

config:
  - type: doc-hero
    hero:
      name: ai-gateway
      text: One address between coding agents and model providers
      tagline: People sign in with their company account instead of an API key. Rules you can test decide which models they may use, what they may spend, and which provider may see their data.
      image: /images/specht.png
      actions:
        - text: Run it on your laptop
          link: /getting-started/quickstart.html
          theme: brand
          icon: mdi:rocket-launch
        - text: What it is
          link: /getting-started/overview.html
          theme: alt
          icon: mdi:eye
        - text: Why it is built this way
          link: /understanding/design-goals.html
          theme: alt
          icon: mdi:lightbulb

  - type: features
    title: What it is for
    features:
      - title: No API keys
        icon: mdi:key-remove
        details: Every request carries a token from your identity provider. Groups in the token decide about models and budgets.
        link: /understanding/sign-in.html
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
        link: /guides/deploy/migrate-from-litellm.html
      - title: Answers during an incident
        icon: mdi:stethoscope
        details: Every refusal says what to do, in the client's own error format. The troubleshooting page lists each one by status and message.
        link: /guides/operate/troubleshooting.html

  - type: VPListCompare
    title: A LiteLLM proxy and ai-gateway
    description: Clients keep their model names and paths. What changes is behind them.
    left:
      title: A LiteLLM proxy
      items:
        - title: Virtual keys
          description: Somebody creates, hands out and rotates a key for every person and pipeline.
        - title: A session ends with its provider
          description: The next provider refuses the encrypted reasoning of the first.
        - title: Retention on trust
          description: Nothing checks what a provider keeps of a prompt.
        - title: The logs
          description: Why a request went where it went is in the logs, if it is anywhere.
        - title: A database on the request path
          description: Inference depends on the database that holds the keys.
    right:
      title: ai-gateway
      items:
        - title: Company sign-in
          description: Every request carries the person's own token from your identity provider.
        - title: A session moves
          description: The gateway converts what the next provider can't read, and the agent goes on.
        - title: Retention with proof
          description: A protected model is called only while the provider's API confirms zero data retention.
        - title: A decision trace
          description: aigw usage explain lists every provider of a route with the reason it was called or passed over.
        - title: Valkey alone
          description: The role that serves requests has no database login, and goes on for five minutes without Valkey.

  - type: custom
---

## Running in four commands

The whole gateway starts on a laptop: three replicas behind a load balancer, workers, Valkey, Postgres, Grafana, and a mock provider that answers for free.
You need Docker and [mise](https://mise.jdx.dev).

::: terminal The gateway on a laptop

```bash
mise install
mise run dev:up
TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
ANTHROPIC_BASE_URL=http://localhost:8080 ANTHROPIC_AUTH_TOKEN=$TOKEN claude
```

:::

[Run it on your laptop](getting-started/quickstart.md) explains each step and shows the output to expect.

## What it looks like

Everyone sees their own budgets, sessions and requests, and administrators see the same for the organization.

![The overview page with a person's budgets and spend](/images/ui/overview.png)

## Where to go

The documentation has four parts, and each page belongs to one of them.
[Getting started](getting-started/overview.md) teaches the gateway step by step on your laptop.
The [guides](guides/use/connect.md) each solve one task.
[Understanding](understanding/design-goals.md) explains why the gateway works the way it does.
The [reference](reference/configuration.md) lists every setting, command, API and code.

| You are | Start with |
|---|---|
| Someone who was given a gateway address | [Connect your coding agents](guides/use/connect.md) |
| New to the gateway | [What ai-gateway is](getting-started/overview.md), then [Run it on your laptop](getting-started/quickstart.md) |
| Evaluating it | [Design goals](understanding/design-goals.md), [The parts and what each one does](understanding/architecture.md) and [Compatibility](reference/compatibility.md) |
| Setting it up for a team | [Write your first configuration](getting-started/first-configuration.md), then [Add providers and models](guides/configure/providers-and-models.md) and [Deploy on Google Cloud](guides/deploy/google-cloud.md) |
| Writing the rules | [Write your first rule](getting-started/first-rule.md), then [Lay out the policy tree](guides/policies/layout.md) |
| Running LiteLLM today | [Move over from LiteLLM](guides/deploy/migrate-from-litellm.md), then [Run a trial beside your gateway](guides/deploy/trial.md) and [Go live](guides/deploy/go-live.md) |
| Managing who gets in | [Users and groups](understanding/users-and-groups.md), then [Provision users and groups with Entra](guides/deploy/entra.md) |
| On call | [Troubleshooting](guides/operate/troubleshooting.md) and [Respond to an alert or an outage](guides/operate/respond.md) |
| Curious what comes next | The [roadmap](project/roadmap.md) |
