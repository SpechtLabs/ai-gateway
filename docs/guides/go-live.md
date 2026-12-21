---
title: Go live
order: 45
icon: mdi:flag-checkered
---

The other guides each cover one job.
This page puts the jobs in the order that takes a team from the repository to its first real users, and marks the steps that nobody has done yet.

::: warning Steps 1 to 3 have never been done
Every test in the repository runs against mock providers and fake cloud APIs.
The steps below that touch a real provider, a real identity provider or Google Cloud are untested, and each one can send you back to the code.
[What is proven so far](../plan.md#what-is-proven-so-far) has the exact state.
:::

Each step ends with a check.
Don't start a step before the check of the one before it passes.

## Step 1: prove the providers from a laptop

This needs no deployment.
With `development: true`, or with an upstream that names no `role` and no `clientID`, the gateway uses your own `aws sso login` and `az login`.

1. Write a configuration with your real upstreams, as in [Write the configuration](configure.md), and run `aigw config validate --online`.
1. Start the gateway against it and work through the tests in [Open facts](../plan.md#open-facts) that need AWS, Azure or Anthropic. S1 comes first: a Codex session that starts at one GPT provider and continues at the other.
1. Run the smaller [checks that only a real provider or client settles](../plan.md#checks-that-only-a-real-provider-or-client-settles), most of which are one request each.
1. Write each finding into the plan, and correct the code where a provider behaves differently from its documentation.

**Check:** a Claude Code session and a Codex session each run for an hour through real providers, a forced outage of one GPT provider doesn't end the Codex session, and the cost the gateway reports for that hour matches the provider's own usage report.

## Step 2: prepare the identity provider

Groups reach the gateway as claims in the token, and with SCIM also from the identity provider itself.
With Entra the claims are app roles, and in both cases only groups that contain people directly count.

1. Run `aigw config validate`. It lists the groups your rules use.
1. Create an app role for each of them, and assign your Entra groups. `deploy/terraform/azure` does both from `app_roles` and `role_groups`.
1. For groups that should give access without an app role, set up [provisioning by SCIM](provision-users-and-groups.md). It can also wait until after step 3, because it needs the address of the deployment.
1. Register `http://localhost:8765/callback` as a redirect address of the app, for `aigw login`, and allow the device code flow if people work on machines without a browser.

**Check:** `aigw login` with a test account, then `GET /api/v1/me`, shows the groups you expect. Move the account to another Entra group, sign in again, and the answer follows. This is test S4.

## Step 3: deploy next to what you run today

1. Decide between [one host name and two](deploy-google-cloud.md#one-host-name-or-two). One is less to set up and is what people expect; a second one for the web UI lets you keep it inside your network while pipelines reach the API.
1. If a gateway already runs in the project, consider [a trial beside it](trial-beside-a-gateway.md) first. It is one service that can be removed again, and it answers most questions of step 1 with real traffic.
1. Follow [Deploy on Google Cloud](deploy-google-cloud.md) to the end. It contains the first run of the migration job, the secrets and the DNS records.
1. Set `api_allowed_cidrs` if pipelines will sign in with tokens of a public issuer.
1. Create the alerts' notification channel, and open the dashboard from [Watch the gateway](observe.md).
1. Do the restore test from [Operate the gateway](operate.md#test-a-restore) once, before any user's spend is in the database.

**Check:** a request without a token gets a 401 from the gateway, a signed-in request gets an answer, `aigw migrate status` says the database is up to date, and **Upstreams** in the web UI, or `aigw_proof_valid`, shows a proof for every upstream that serves a model under `retention: none`.

## Step 4: move yourself, then one group

1. Connect your own coding agents with [Connect your coding agents](../getting-started/connect-a-client.md) and work through it for a week.
1. If a setup tool writes the client configuration at your company, check it against [what clients lose](migrate-from-litellm.md#what-clients-lose).
1. Give the first group its access in `modelAccess`, with limits you can defend, and tell them where [Troubleshooting](troubleshooting.md) is.
1. When someone asks why their request ran at another provider, answer with `aigw usage explain <request ID>`, as in [Why did my request go to another provider](troubleshooting.md#why-did-my-request-go-to-another-provider).
1. Compare the gateway's cost per provider with the provider's invoice after the first full week.

**Check:** the two cost figures differ by less than you would argue about with finance, no request of that week failed with a status `502` whose side is `gateway` in **Providers** of the web UI, and nobody had to ask you what an error message means.

## Step 5: move the rest

Budgets start at zero on the day a person moves, so move a group on the first day of a budget window where that matters.
Keep the old gateway running until the last group has moved and one more budget window has passed.

From here on every change goes out as a [rollout](rollout.md), with a shadow run before the first user sees it.

## What can wait

- Oracle Cloud, until its own tests in the plan (S13) have run.
- Enforcing secret detection for everyone. Run the detectors in `flag` mode for the first weeks and enforce the quiet ones.
- The auto models, which pick a model by simpler facts than LiteLLM's router does. Offer the real models first and add `auto` when someone asks.
