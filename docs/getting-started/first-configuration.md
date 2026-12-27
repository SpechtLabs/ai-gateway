---
title: Write your first configuration
icon: mdi:file-cog
---

In this step you write the smallest configuration that serves one model to people who sign in with an identity provider, and let `aigw` check it.
Nothing is started and no provider is called: by the end, `aigw config validate` says the file is valid and `aigw models get` shows one model that everyone may use.

The gateway reads two things.
One YAML file names what exists: the issuers, the upstreams, the models, groups of models and the budgets.
A directory of [Sigil](https://github.com/spechtlabs/sigil) policies decides about them: who gets which model, where it runs, and which API formats reach it.
You write the file first and the three policies after it, and the check tells you each time what is still missing.

## Build aigw

In the clone from [Run it on your laptop](quickstart.md), build the binary and put it on the `PATH` of this terminal:

```console
$ mise run build
$ export PATH="$PWD/bin:$PATH"
$ aigw version
aigw dev (none, unknown)
```

A build from a clone calls itself `dev`; a release prints its version there.

## Write the file

Make a directory for the configuration and save this in it as `aigw.yaml`:

```bash
mkdir -p ~/first-gateway/policies
cd ~/first-gateway
```

```yaml
server:
  publicURL: "https://ai.example.com"

state:
  redis: { address: "valkey.internal:6379", password: "env://AIGW_REDIS_PASSWORD", tls: true }

store:
  postgres:
    address: "postgres.internal:5432"
    username: aigw
    password: "env://AIGW_POSTGRES_PASSWORD"

sealing:
  active: "2026-12"
  keys:
    - { id: "2026-12", secret: "env://AIGW_SEALING_KEY" }

auth:
  issuers:
    - name: company
      issuer: "https://login.example.com"
      audiences: ["<client-id>"]
      userClaim: sub
      nameClaim: email
      groupsClaim: groups
      maxTokenAge: 2h
  adminGroups: [ai-admins]

upstreams:
  anthropic:
    type: anthropic
    apiKey: "env://ANTHROPIC_API_KEY"
    residency: global
    models:
      - model: claude-sonnet-5-5
        price: { input: 2, output: 10, cacheRead: 0.1, cacheWrite: 2.5, cacheWrite1h: 4 }

modelGroups:
  general: ["*"]

budgets:
  - name: weekly
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 50

policies: ./policies

models:
  - name: claude-sonnet-5-5
    displayName: Claude Sonnet 5.5
```

The host names and the client ID are placeholders, and the file validates with them.
Read it from the top:

- `state` and `store` are the Valkey and the Postgres the gateway uses.
- `sealing` names the key that protects encrypted reasoning on its way through the clients.
- `auth.issuers` says whose tokens count. `userClaim` has to be a value that never changes for a person, because spend is stored under it, and `groupsClaim` names the claim whose values the rules call a group.
- `upstreams` are the places a model can run, each with the models it offers and their prices in US dollars per million tokens.
- `modelGroups` gives a name to several models. The rules about access hand out these names.
- `budgets` sets a window and the limit of everyone without another one, in US dollars.
- `models` is the list of what exists. A model that a provider has and this list lacks can't be called.

No secret is a value in this file.
A field that holds one takes a reference, and `env://ANTHROPIC_API_KEY` means the environment variable of that name.

## Check it

```console
$ aigw config validate --config aigw.yaml
Error: There are no policies.
  - Point the setting `policies` at the directory with the `.sigil` files, or remove it.
```

The file names a directory of policies, and the directory is empty.
Nobody gets a model without a rule, no model runs without a route, and no format reaches an upstream without a rule that names it, so the smallest gateway has three policies.

## Say who gets the model

Save this as `policies/access.sigil`.
The file names are yours to choose, because the header says what a file is.

```sigil
policy gateway.access: GatewayAccess@1

when true {
  models(reason: everyone, groups: ["general"])
}
```

The header says that this is a policy of the kind `GatewayAccess`.
The one rule holds for everyone, and its decision gives them the model group `general`, with a reason you make up: the trace of a request shows it later.

Validate again:

```console
$ aigw config validate --config aigw.yaml
warning  There is no policy of the kind `GatewayModel`, so no model runs anywhere.
warning  There is no policy of the kind `GatewayTranslation`, so no request reaches an upstream.
warning  No rule routes the model "claude-sonnet-5-5" for anybody who was asked for, so it runs nowhere for them.
The rules were asked for every model, MCP server and budget of the configuration, for a person without groups and for each known group alone. Rules that depend on anything else, such as a single user, several groups together or the client, are not covered.
Groups the rules were asked for: ai-admins. Name the others with `--group`.
aigw.yaml is valid: 1 model at 1 upstream.
```

The file is valid now, and the three warnings name the two policies that are left.
`validate` doesn't read the rules as text.
It asks them about every model of the file, for a person without groups and for each group it knows, and reports what comes back.

## Say where the model runs

Save this as `policies/models.sigil`:

```sigil
policy gateway.models: GatewayModel@1

match model.name {
  like "claude-*" => route(reason: only_provider, via: [Step(upstream: "anthropic")])
}
```

A `match` block compares the name of the model with one pattern per line.
This line sends every Claude model to the upstream `anthropic` from the file.

```console
$ aigw config validate --config aigw.yaml
warning  There is no policy of the kind `GatewayTranslation`, so no request reaches an upstream.
warning  A request for "claude-sonnet-5-5" in the format messages or responses or chat reaches no upstream of the rule at models.sigil:4: no rule of the policy about translation names the pair.
...
aigw.yaml is valid: 1 model at 1 upstream.
```

The model has a route, and no request may take it yet.

## Say which formats reach it

A client sends a request in one of three formats: Anthropic's Messages, OpenAI's Responses or OpenAI's chat completions.
The upstream `anthropic` speaks Messages.
Save this as `policies/translation.sigil`:

```sigil
policy gateway.translation: GatewayTranslation@1

when from == to {
  pass(reason: same_format)
}
```

It lets a request through that already has the upstream's format, which is all that Claude Code at Anthropic's own API needs.

## Check all of it

`aigw policy check` compiles the policies the way the gateway does:

```console
$ aigw policy check policies
✓ checked 3 files, no problems found
```

Then the configuration, with the policies it names:

```console
$ aigw config validate --config aigw.yaml
warning  A request for "claude-sonnet-5-5" in the format responses or chat reaches no upstream of the rule at models.sigil:4: no rule of the policy about translation names the pair.
The rules were asked for every model, MCP server and budget of the configuration, for a person without groups and for each known group alone. Rules that depend on anything else, such as a single user, several groups together or the client, are not covered.
Groups the rules were asked for: ai-admins. Name the others with `--group`.
aigw.yaml is valid: 1 model at 1 upstream.
```

The one warning that is left is meant.
This gateway takes Messages requests only, because the translation policy has one rule, and a request from Codex, which speaks Responses, would be refused.

Ask what the configuration adds up to:

```console
$ aigw models get --config aigw.yaml
MODEL              UPSTREAMS  ACCESS
claude-sonnet-5-5  anthropic  everyone
```

One model, at one upstream, for everyone who can sign in.

## Break it once

A rule that names something the file doesn't have is an error, and you find out here and not from a failed request.
Change `anthropic` to `anthropc` in `policies/models.sigil` and validate:

```console
$ aigw config validate --config aigw.yaml
error    The rule at models.sigil:4 routes "claude-sonnet-5-5" to the upstream "anthropc", which is not in `upstreams`.
...
Error: The policies and aigw.yaml disagree in 1 place.
  - Correct the rules or the configuration named above.
  - Run `aigw policy check` on the policies for mistakes in a rule itself.
```

The command exits with 1, so a pipeline stops on it.
A key the file doesn't know is refused the same way, and a gateway doesn't start with either mistake, so a typo can't switch a rule off without anyone noticing.
Put `anthropic` back before you go on.

## Next

The configuration of the stack on your laptop, `deploy/local/aigw.yaml`, is this file with more upstreams and models, and `deploy/local/policies` holds the same three kinds of policy.
[Write your first rule](first-rule.md) changes one of them on the running stack.
