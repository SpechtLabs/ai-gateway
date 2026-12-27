---
title: What ai-gateway is
icon: mdi:eye
---

ai-gateway is one address between coding agents and the providers of AI models.
Claude Code, Codex and any other program that speaks Anthropic's or OpenAI's API send their requests to it, and it forwards each one to a provider that may run the model: Anthropic, Amazon Bedrock, Microsoft Foundry, Oracle or Vercel.

Nobody gets an API key.
A person signs in with their company account, the request carries the token of that sign-in, and the groups in the token decide which models the person may use and what they may spend.
A refused request says why, in the error format the program already understands:

```json
{
  "type": "error",
  "error": {
    "type": "permission_error",
    "message": "Your account doesn't have access to \"claude-fable-5-2\". You can use claude-sonnet-5-5, claude-haiku-5-5, haiku.",
    "aigw_code": "model_not_allowed"
  },
  "request_id": "01a2b746-3fcd-7a76-b7f6-59be9dc9845d"
}
```

## Who uses it

Three kinds of people meet the gateway, and each sees a different side of it.

People with a coding agent get an address from their company.
They run `aigw login` and `aigw setup` once, and from then on their agent signs in by itself and the model picker shows what they may use.

A platform team decides what exists and who gets it.
A YAML file lists the providers, the models and the budgets, and rules written in [Sigil](https://github.com/spechtlabs/sigil) decide about them: who gets which model, where it runs, which provider may see the data.
The rules have tests, so a change is checked in a pull request before it reaches anyone.

Operators run it.
They deploy one binary in three roles, watch it on a dashboard, and find any single request by its ID when somebody asks why it failed.

## The parts

```mermaid
flowchart LR
  A["Coding agents<br/>Claude Code, Codex, ..."] -- "request + token" --> S["serve<br/>inference API"]
  B["Browser and aigw"] --> D["admin<br/>web UI, usage API"]
  I["Identity provider"] -. "signs the tokens" .-> A
  S --> P["Providers"]
  S <--> V[("Valkey<br/>budgets, sessions")]
  W["worker<br/>background jobs"] <--> V
  W --> G[("Postgres<br/>usage, audit log")]
  D --> G
  F["aigw.yaml + policies"] -. "read by" .-> S
```

- `serve` answers the requests of the coding agents. It verifies the token, asks the rules, picks a provider, translates between API formats where the provider speaks another one, and streams the answer back. It has no database login.
- Valkey holds what every replica has to agree on while a request runs: what a person has spent, which provider a session is on, how much of a quota is used.
- `worker` does what can wait. It writes the usage to Postgres, settles the requests of a replica that died, and picks up changed rules.
- `admin` serves the web UI and the usage API, where people see their budgets and requests and administrators see the same for everyone.
- The identity provider is yours. The gateway only checks the signature and the claims of the tokens it issues.

All of it is one program, `aigw`, which is also the command people run on their own machine to sign in.
[The parts and what each one does](../understanding/architecture.md) explains why the roles are split this way.

## What it does not do

It runs no model.
Every answer comes from a provider you have an account at, and the gateway decides which one and under which conditions.

It has no API keys and no virtual keys for people, so there is nothing to hand out, rotate or revoke.
A program that sends a key instead of a token gets a 401.

It doesn't offer a model because a provider released it.
A model can be called once it is in the configuration and a rule routes it, and not before.

It writes no prompt and no answer into its logs.
Keeping the content of requests is a setting of its own, off unless you turn it on, and [What is logged and what never is](../understanding/data.md) says who can read it then.

It is no chat window.
The web UI shows budgets, sessions, models and the audit log; the conversations happen in the coding agents.

## Where to go next

If you were given the address of a gateway and want your coding agent to use it, you don't need the rest of this section: go to [Connect your coding agents](../guides/use/connect.md).

If you want to see what the gateway does before you decide anything, [Run it on your laptop](quickstart.md) starts all of it with a mock provider in a few minutes, and three steps build on that:

1. [Write your first configuration](first-configuration.md): one model at one provider, with the three policies it needs.
1. [Write your first rule](first-rule.md): give a group a model, test the rule and watch the refusal turn into an answer.
1. [Connect a coding agent](connect-a-coding-agent.md): sign in at the local gateway and point Claude Code at it.

If you are about to run it for a company, read [Design goals](../understanding/design-goals.md) first and then [Deploy on Google Cloud](../guides/deploy/google-cloud.md).
