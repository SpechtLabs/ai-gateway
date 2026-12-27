---
title: Find out why a request was refused
icon: mdi:help-circle-outline
---

Your coding agent shows an error from the gateway, and you want to know what it means and what to do.
This guide gets you from the message to the cause, and to what your admin needs if the cause is not yours to fix.

You need `aigw` and a sign-in, as in [Connect your coding agents](connect.md).

## Read the message

The gateway writes its refusals for people, and your coding agent shows the text as it is.
Start with the status:

| Status | Meaning | Do this |
|---|---|---|
| 401 | The token is missing or expired | Run `aigw login` |
| 403 | Your groups don't include this model, a rule refused the request, or no provider can prove zero data retention | Read the message, it says which one |
| 429 | Your budget is used up, you have too many requests running at once, or every provider is at its limit | The message says which one, and when the budget starts over |

A 403 and a used-up budget come with `X-Should-Retry: false`: sending the same request again changes nothing.

The usual messages, and what each asks of you:

| Message | Do this |
|---|---|
| `Your account doesn't have access to "<model>". You can use <models>.` | Pick one of the models it lists, or ask your admin for the model |
| `Your budget "<name>" is used up ($<spent> of $<limit>). It starts over in <time>, on <day>.` | Wait for the time it names, or ask your admin for a grant until then |
| `You have too many requests running at once.` | Let some finish. A coding agent with many sub-agents reaches this |
| `Your prompt contains a secret.` | Remove the secret from the conversation, and rotate it, because it already sits in the history of your coding agent |
| `Your token expired at <time>.` or `You are not signed in.` | Run `aigw status`, which prints the command that fixes it |
| A text in the words of your own company, followed by `The rule's reason is "<reason>".` | Do what it says. A rule of your organization refused the request |

[Troubleshooting](../operate/troubleshooting.md) lists every message with its cause, by status.

## Check your side first

```bash
aigw status
```

It checks the sign-in, the gateway and each connected program, and prints the command that fixes the first thing that is wrong.
It also finds a key in your shell that a program sends in place of your sign-in.

## List what was refused

`aigw usage refusals` lists the requests the gateway refused before it called a provider, the newest first, for the last day:

```console
$ aigw usage refusals
AT                   REQUEST                               MODEL             STATUS  ERROR              REASON
2026-12-27 11:32:44  01a2b746-3fea-7e43-9ed2-cf8d81c41041  claude-fable-5-2  403     model_not_allowed  No rule of the policy about access grants the person a model group with "claude-fable-5-2".
```

`--since 7d` looks further back.
A refused request has no usage, so `aigw usage get` doesn't count it.

## Ask about one request

Every answer of the gateway has the header `X-Aigw-Request-Id`, and the list above has the same ID in the column `REQUEST`.
`aigw usage explain` shows what the gateway decided about that request:

```console
$ aigw usage explain 01a2b746-3fea-7e43-9ed2-cf8d81c41041
Model:    claude-fable-5-2
Refused:  No rule of the policy about access grants the person a model group with "claude-fable-5-2". (status 403, model_not_allowed)
```

The status and the code in brackets are the ones your program got.
[Error codes](../../reference/errors.md) lists every code, and [Trace codes](../../reference/trace-codes.md#why-the-gateway-refused-it) the reasons after `Refused:`.

You can look at your own requests.
The web UI shows the same for a request you open there.

If the command finds no record, one of these is the reason:

- The request had no valid token. Anybody can send such a request, so the gateway keeps nothing for it.
- You sent many refused requests in a row. The gateway records the first six of a person in a minute and counts the rest.
- The request is older than the gateway keeps refusals, which is 30 days unless your admin changed it.

## Give your admin what they need

If the message doesn't help, send your admin the request ID.
With it they find the request in one search, with the rule that decided, and they don't need your prompt for that: the gateway keeps nothing of it in its logs.

## If a model is missing from the picker

A model you may not use is never offered, so a missing model is the same refusal seen earlier.

- In Claude Code, only Claude models come from the gateway's list by themselves. `aigw setup` adds the others to the picker by name; run it again after your models changed.
- In Codex, no model appears if the gateway's address doesn't start with `https`.
- `aigw models get` lists what you may use right now. If the model isn't there, your groups don't include it, and your admin decides about that.
