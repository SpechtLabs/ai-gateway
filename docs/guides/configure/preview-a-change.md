---
title: See what a change does before it ships
icon: mdi:compare
---

Use this guide in the pull request that changes the configuration or a policy.
`aigw config diff` answers who gains or loses a model, what runs somewhere else, whose budget changes and what costs something else.

## Before you start

- The changed configuration and its policies in your working tree.
- The older version of both, from git or from wherever you keep them.
- The `aigw` binary. The comparison needs no running gateway.

## Compare with the version on main

1. Write the older configuration and its lock file next to each other:

   ```bash
   git show main:aigw.yaml > old.yaml
   git show main:aigw.lock.yaml > old.lock.yaml
   ```

2. Compare:

   ```bash
   aigw config diff old.yaml --config aigw.yaml
   ```

   The command prints one line for each consequence.
   It compares the policies too.
   The older ones are those the older configuration names, so check the older tree out as well, or name it in the next step.

3. If the older policies live elsewhere, name the directory or the zip file:

   ```bash
   git worktree add ../main-tree main
   aigw config diff old.yaml --config aigw.yaml --old-policies ../main-tree/policies
   ```

## Read the output

This is the example configuration against policies in which engineering had $400 a week, security had no rule for Daybreak, and `gpt-6.1-sol` ran on Bedrock alone:

```console
$ aigw config diff docs/config.example.yaml --config docs/config.example.yaml --old-policies old-policies
budget     group engineering: session $25.00, weekly $400.00, fable-weekly $40.00 -> session $25.00, weekly $600.00, fable-weekly $40.00
access     group security gains gpt-daybreak-blue-6-luna, gpt-daybreak-blue-6-sol
route      gpt-6.1-sol: bedrock (global.openai.gpt-6.1-sol) -> bedrock (global.openai.gpt-6.1-sol), then foundry-gpt (gpt-6.1-sol)
price      gpt-6.1-sol: bedrock $2 in / $10 out -> bedrock $2 in / $10 out, foundry-gpt $2 in / $10 out
```

| Line | Says |
|---|---|
| `access` | Who gains or loses a model |
| `route` | Which model runs somewhere else |
| `retention` | Which model runs under another retention |
| `budget` | Whose limit changes |
| `price` | What costs something else |

`Nothing changes for anybody.` is the answer for a change without effect.

## Cover what the comparison can't see

The rules of a policy can't be listed, so both sides are asked for a person without groups and for one person in each group.
The groups are the ones the configurations name and the ones a rule tests with `"name" in user.groups`.

1. Add a group the comparison doesn't find by itself:

   ```bash
   aigw config diff old.yaml --config aigw.yaml --group engineering --group sales
   ```

2. Write a test case for a rule about a single user or about two groups together.
   Such a change doesn't show in the comparison.
   [Check, test and explain rules](../policies/test.md) shows the format of a case.

## Try it on real requests

A comparison of two files says what the rules decide, and nothing about your traffic.
To see what a candidate decides on copies of real requests, start a shadow run against the gateway that is live:

```bash
aigw shadow start --policies ./policies --for 1h
aigw shadow report
```

The live gateway goes on answering.
Nobody's request changes, and no provider is called twice.
`--tag <name>` in place of `--policies` copies a share of the requests to a candidate that `shadow.candidates` in the configuration lists, which is how a new configuration or a new image is tried.
[Roll out a new version](../deploy/rollout.md) puts the commands in order, and [Work on the local stack](../develop/local-stack.md#compare-two-versions) has a run you can try on your laptop.

## When the change takes effect

A changed configuration takes effect with a new revision of the gateway, never while it runs.
The policies and the user limits do reload while the gateway runs, within about a minute.
A new rule about access, a route or a limit therefore needs no revision.
[Publish a change to the rules](../policies/publish.md) describes what happens then.

## Related

- [Commands](../../reference/commands.md#check-the-configuration) lists the flags of `aigw config diff` and `aigw config validate`.
- [Roll out a new version](../deploy/rollout.md) covers the rollout itself.
