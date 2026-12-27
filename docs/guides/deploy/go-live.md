---
title: Go live
icon: mdi:flag-checkered
---

The other guides each cover one job.
This page puts the jobs in the order that takes a team from the repository to its first users.

Each step ends with a check.
Don't start a step before the check of the one before it passes.

You need a Google Cloud project, accounts at your providers, and an identity provider you may register an app in.

## Step 1: check your providers from a laptop

This needs no deployment.
With `development: true`, or with an upstream that names no `role` and no `clientID`, the gateway uses your own `aws sso login` and `az login`.

1. Write a configuration with your real upstreams, as in [Add providers and models](../configure/providers-and-models.md), and run `aigw config validate --online`.
1. Start the gateway against it with `aigw all`, and connect Claude Code and Codex as in [Connect your coding agents](../use/connect.md).
1. Work in both for an hour, with tool calls, a subagent and a compacted session.
1. Block the first provider of a GPT model for a few minutes, for example with a wrong deployment name, and go on working in Codex. `aigw usage explain <request ID>` shows the move to the second provider.
1. If a model of yours is at a provider the [compatibility page](../../reference/compatibility.md#model-providers) lists as conformance-tested, send it a request with tools and one with streaming before you offer it.

**Check:** a Claude Code session and a Codex session each run for an hour through real providers, a forced outage of one GPT provider doesn't end the Codex session, and the cost the gateway reports for that hour matches the provider's own usage report.

## Step 2: prepare the identity provider

Groups reach the gateway as claims in the token, and with SCIM also from the identity provider itself.
With Entra the claims are app roles, and in both cases only groups that contain people directly count.

1. Run `aigw config validate`. It lists the groups your rules use.
1. Create an app role for each of them, and assign your Entra groups. `deploy/terraform/azure` does both from `app_roles` and `role_groups`.
1. For groups that should give access without an app role, set up [provisioning by SCIM](entra.md). It can also wait until after step 3, because it needs the address of the deployment.
1. Register `http://localhost:8765/callback` as a redirect address of the app, for `aigw login`, and allow the device code flow if people work on machines without a browser.

**Check:** `aigw login` with a test account, then `GET /api/v1/me`, shows the groups you expect. Move the account to another Entra group, sign in again, and the answer follows.

## Step 3: deploy next to what you run today

1. Decide between [one host name and two](google-cloud.md#one-host-name-or-two). One is less to set up and is what people expect; a second one for the web UI lets you keep it inside your network while pipelines reach the API.
1. If a gateway already runs in the project, consider [a trial beside it](trial.md) first. It is one service that can be removed again, and it shows the gateway with real traffic.
1. Follow [Deploy on Google Cloud](google-cloud.md) to the end. It contains the first run of the migration job, the secrets and the DNS records.
1. Set `api_allowed_cidrs` if pipelines will sign in with tokens of a public issuer.
1. Create the alerts' notification channel, and open the dashboard from [Watch the gateway](../operate/observe.md).
1. Do the restore test from [Replace the sealing key and test a restore](../operate/maintain.md#test-a-restore) once, before any user's spend is in the database.

**Check:** a request without a token gets a 401 from the gateway, a signed-in request gets an answer, `aigw migrate status` says the database is up to date, and **Upstreams** in the web UI, or `aigw_proof_valid`, shows a proof for every upstream that serves a model under `retention: none`.

## Step 4: move yourself, then one group

1. Connect your own coding agents with [Connect your coding agents](../use/connect.md) and work through it for a week.
1. If a setup tool writes the client configuration at your company, check it against [what clients lose](migrate-from-litellm.md#what-clients-lose).
1. Give the first group its access with a rule of the access policy, with limits you can defend, and tell them where [Troubleshooting](../operate/troubleshooting.md) is.
1. When someone asks why their request ran at another provider, answer with `aigw usage explain <request ID>`, as in [Find out why a request was refused](../use/refused-request.md) and [Why did my request go to another provider](../operate/troubleshooting.md#why-did-my-request-go-to-another-provider).
1. Compare the gateway's cost per provider with the provider's invoice after the first full week.

**Check:** the two cost figures differ by less than you would argue about with finance, no request of that week failed with a status `502` whose side is `gateway` in **Providers** of the web UI, and nobody had to ask you what an error message means.

## Step 5: move the rest

Budgets start at zero on the day a person moves, so move a group on the first day of a budget window where that matters.
Keep the old gateway running until the last group has moved and one more budget window has passed.

From here on every change goes out as a [rollout](rollout.md), with a shadow run before the first user sees it.

## What can wait

- Oracle Cloud, until the first groups work on the other providers.
- Enforcing secret detection for everyone. Run the detectors in `flag` mode for the first weeks and enforce the quiet ones.
