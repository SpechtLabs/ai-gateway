---
title: Publish a change to the rules
icon: mdi:publish
---

Use this guide to bring a changed policy tree to a running gateway.
The policies reload while the gateway runs, so a new rule needs no new revision.

## Before you start

- A tree that passes `aigw policy check` and `aigw policy test`, as in [Check, test and explain rules](test.md).
- Write access to the place the setting `policies` names: a directory, a zip file, or `gs://bucket/object.zip`.

## Publish the tree

1. Check and test the tree once more:

   ```bash
   aigw policy check policies
   aigw policy test policies
   ```

2. For a bucket, pack the tree into one zip file:

   ```console
   $ aigw policy pack policies --out policies.zip
   Wrote policies.zip, version 35275dede775, with policies of GatewayAccess, GatewayBudget, GatewayModel, GatewayRequest, GatewayServerRoute, GatewayTool, GatewayTranslation, SecretFinding.
   ```

   The same policies always give the same file.
   Tests and everything that is no `.sigil` file stay out, and a tree that doesn't compile is not packed.

3. Put the file, or the directory, where `policies` points.
   For a bucket, upload it as the object the setting names:

   ```bash
   gcloud storage cp policies.zip gs://<bucket>/policies.zip
   ```

4. Wait about a minute.
   A worker looks for a new version every minute, checks that it compiles, and hands it to the replicas.

## Check that it worked

1. Look at the metric `aigw_document_invalid`.
   It is 0 when the tree the worker found compiles, and stays at 1 until a tree compiles in full.

2. Send a request the new rule decides, and run `aigw usage explain <request ID>`.
   The line about the decision names the rule with its file and its line.

## When the new tree is broken

The worker publishes a tree only when every kind compiles.
If your change breaks one policy, every replica keeps the whole last version, so a mistake in a route can't switch off the rules about access or secrets.

1. Read the log of the worker, which names the file and the line.
2. Correct the tree and publish it again.

A gateway doesn't start with a tree that doesn't compile either.
That holds for `aigw all`, which stops at its start and says which file is wrong, so a rollout with a broken tree ends at its first new process.
A worker of its own starts anyway, reports the tree as it does while it runs, and keeps the last valid version published.

## When the rules change with a rollout

A rollout can bring new rules together with a new configuration, such as a new issuer and the rule that limits it.
Which rules decide in the meantime depends on how the gateway runs.

With `aigw all`, each process decides with the rules and the limits file it read itself, from its first request on.
The process of the deployment before still runs for a moment and publishes its own files every minute.
The new process leaves those alone, and the old one does the same with the new ones.

With `serve` and the workers apart, a replica has no files and takes what the workers publish.
Replace the workers first, as [Roll out a new version](../deploy/rollout.md) does, and wait until none of the old ones runs.
While old and new workers run side by side, each publishes its own tree every minute, so the replicas can go back to the old rules for up to a minute.
Start the new replicas after that minute if the new configuration must never meet the old rules.

## When a changed rule applies

A changed rule applies to the next request, with two exceptions that protect running work.
A session keeps the model a `serve` gave it, and it stays on the upstream it started on while that one is healthy.

The file with user limits reloads the same way, within a minute.
The configuration doesn't: a changed model, budget or upstream takes effect with a new revision, as [Roll out a new version](../deploy/rollout.md) describes.

## Related

- [Policies](../../reference/policies/index.md#loading) defines how a tree loads and what happens when a rule can't be evaluated.
- [Rules and inventory](../../understanding/policies.md#when-a-published-tree-is-broken) explains why a broken tree changes nothing.
- [See what a change does before it ships](../configure/preview-a-change.md) shows a change's consequences before you publish it.
