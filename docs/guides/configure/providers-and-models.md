---
title: Add providers and models
icon: mdi:cloud-plus-outline
---

Use this guide to add a model, to add a second provider for a model you already serve, or to bring the prices in the configuration up to date.

## Before you start

- A configuration that validates, such as the one from [Write your first configuration](../../getting-started/first-configuration.md).
- The `aigw` binary on your machine. None of the commands here needs a running gateway.
- For `aigw config resolve` without `--public`: a login at each provider, because it asks the provider's own API.

`aigw config schema > aigw.schema.json` writes a JSON Schema, which gives an editor completion and marks unknown keys while you type.

## Add the upstream and the model

1. Add the provider under `upstreams` and list the model there.
   This is a second place for `claude-sonnet-5-5` to run, next to an upstream named `anthropic`:

   ```yaml
   upstreams:
     bedrock:
       type: bedrock
       region: us-east-1
       role: "arn:aws:iam::<account>:role/aigw"
       profileScope: global
       residency: global
       models:
         - model: claude-sonnet-5-5
   ```

   [`upstreams`](../../reference/configuration.md#upstreams) lists the keys of every type of provider.

   Secrets are never values in this file.
   A field that holds one, such as `apiKey`, takes a reference: `env://NAME` for an environment variable, `file:///path` for a file, or `gcp-sm://project/name` for Google Secret Manager.

2. For a model the gateway doesn't serve yet, add it to `models` too:

   ```yaml
   models:
     - name: claude-sonnet-5-5
       displayName: Claude Sonnet 5.5
   ```

   `models` is the list of what exists.
   A model that a provider has and this list lacks can't be called, so a provider's new release never appears by itself.
   An upstream that lists a model `models` doesn't have fails the validation.

## Look up prices and names

Typing prices by hand works for one model and not for thirty.

1. Ask the providers for the exact model string, the price and the context window of every model:

   ```bash
   aigw config resolve --config aigw.yaml            # signs in to the providers
   aigw config resolve --config aigw.yaml --public   # public price lists only
   ```

   The command writes `aigw.lock.yaml` next to the configuration.

2. Review the lock file and commit it with the configuration.
   The running gateway reads nothing else, so a new deployment at a provider can't change your traffic.

3. Deploy the two together.
   On a disk the gateway finds the lock file next to the configuration.
   For a bucket, join them into one file, because the generation you deploy names one object:

   ```bash
   aigw config bundle --config aigw.yaml > bundle.yaml
   ```

## Set a price of your own

A `price` in the configuration wins over the lock file, which is how a negotiated rate goes in:

```yaml
upstreams:
  anthropic:
    type: anthropic
    apiKey: "env://ANTHROPIC_API_KEY"
    residency: global
    models:
      - model: claude-sonnet-5-5
        price: { input: 2, output: 10, cacheRead: 0.1, cacheWrite: 2.5, cacheWrite1h: 4 }
```

Prices are US dollars per million tokens.

For a rate that covers every model of an upstream, set `discount: 10%` on the upstream instead.
It lowers the looked-up rates and leaves the ones you typed alone.

A model without any price is refused, because it would pass every budget.
`price: free` is the one way to say that a model costs nothing per token.

## Route the model

A model runs nowhere until a rule of the kind `GatewayModel` routes it.
Name the upstreams in the order you prefer:

```sigil
policy gateway.models: GatewayModel@1

match model.name {
  like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "anthropic")])
}
```

[Route a model with failover and a quota share](../policies/routing.md) has the rest, and [How failover keeps a session alive](../../understanding/failover.md) explains when a session moves to the second upstream and what moving costs.

## Check that it worked

1. Validate the configuration with its policies:

   ```bash
   aigw config validate --config aigw.yaml
   ```

   The last line counts what it found, here `aigw.yaml is valid: 1 model at 2 upstreams.`
   Before the lock file exists, the same command names what is missing:

   ```console
   $ aigw config validate --config aigw.yaml
   Error: The configuration has one problem.
     - The price of "claude-sonnet-5-5" at upstream "bedrock" is incomplete. Run `aigw config resolve`, or set input and output, and for Claude also cacheRead, cacheWrite and cacheWrite1h. A model without a price can't be charged.
   ```

2. Look at where each value of the model came from:

   ```console
   $ aigw models explain claude-sonnet-5-5 --config aigw.yaml --upstream bedrock
   claude-sonnet-5-5 at bedrock
     id                    global.anthropic.claude-sonnet-5-5  catalog (aws model card)
     formats               messages                            catalog (documentation)
     price.input           2                                   catalog (aws price list)
     price.output          10                                  catalog (aws price list)
     price.cacheRead       0.1                                 catalog (aws price list)
     price.cacheWrite      2.5                                 catalog (aws price list)
     price.cacheWrite1h    4                                   catalog (aws price list)
     limits.contextWindow  1000000                             catalog (aws model card)
     limits.maxOutput      128000                              catalog (aws model card)
     quota.outputWeight    10                                  catalog (aws model card)
     retires               2027-09-28                          catalog (aws model card)
     residency             global                              config
     route                 bedrock, then anthropic             policies (models.sigil:4, bedrock_first)
     retention             no rule                             default
     access                everyone                            policies
   ```

   A value you typed shows `config` in the last column, and the `route` line names the rule that sends the model there.
   Without `--upstream` the command prints one block per upstream.

A changed configuration takes effect with a new revision of the gateway.
[See what a change does before it ships](preview-a-change.md) shows how to read its consequences first.

## Related

- [Configuration](../../reference/configuration.md) lists every key, and [`config.example.yaml`](../../config.example.yaml) is a full file with 30 models at 8 upstreams.
- [Give groups models and budgets](groups-and-budgets.md) decides who may call the model you added.
