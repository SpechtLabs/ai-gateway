---
title: Commands
order: 20
icon: mdi:console
---

`aigw` is one binary for the servers and for the people who use them.
`aigw <command> --help` prints the flags and examples of the version you run.

Two flags work with every command:

| Flag | Default | Meaning |
|---|---|---|
| `--config <file>` | `AIGW_CONFIG`, else `aigw.yaml` | The configuration: a path, or `gs://bucket/object#generation` |
| `-o`, `--output <format>` | `text` | `json` prints data without decoration, for scripts |

An error is printed once, with what to do about it and the cause after `because:`, and the command exits with a status other than 0.
A mistake in the command itself, such as an unknown flag, exits with 2; every other failure exits with 1.

## Run the gateway

Each of these runs one role until it is stopped, and reads the configuration.
[How a request travels](../understanding/request-path.md#the-parts) explains the roles.

| Command | Does | Port |
|---|---|---|
| `aigw serve` | Answers inference requests | 8080 |
| `aigw worker` | Stores usage, fetches proofs of zero data retention, reloads limits and policies, settles the requests of dead replicas | 8081 |
| `aigw admin` | Serves the web UI and the usage API | 8082 |
| `aigw migrate` | Brings the database up to date, and ends. Run it before a new version starts. `--dry-run` only says what it would do | none |
| `aigw migrate status` | Shows which changes the database has, which it needs, and which indexes are still being built | none |

## Sign in

### `aigw login [gateway]`

Asks the gateway where to sign in, opens the browser, and keeps the session in the keychain of the operating system.
The app at the issuer needs `http://localhost:8765/callback` as a redirect address.
Without an address, it signs in again at the gateway of the last sign-in.
`--no-browser` prints the address to open on another machine and asks you to paste the address the browser ends on.

| Flag | Environment variable | Meaning |
|---|---|---|
| `--issuer <address>` | `AIGW_LOGIN_ISSUER` | Sign in here, in place of what the gateway says |
| `--client-id <id>` | `AIGW_LOGIN_CLIENT_ID` | The app at the issuer |
| `--scope <scopes>` | | Scopes to request. Default: `openid`, `email`, `profile`, `offline_access` |
| `--token access\|id` | `AIGW_LOGIN_TOKEN` | Which token to send to the gateway. `id` is for issuers whose access tokens aren't JWTs, such as tsidp |
| | `AIGW_LOGIN_CLIENT_SECRET` | For an issuer that demands a client secret |
| | `AIGW_GATEWAY` | The gateway's address, if not on the command line |

```bash
aigw login https://ai.example.com
aigw login --issuer https://login.example.com --client-id 1234
```

### `aigw token`

Prints a token for the gateway on stdout, and renews it first if it is about to expire.
Coding agents run this command whenever they need a token; `aigw setup` writes it into their settings.
With `-o json` the answer also has `expiresAt`.
The token is a secret: until it ends, it lets anyone act as you at the gateway.

### `aigw logout`

Removes the session from the keychain.
Claude Code and Codex stay connected to the gateway; `aigw setup --remove` disconnects them.

### `aigw status`

Shows the sign-in, the gateway and the connected programs, each with the command that fixes what is missing.
It exits with 1 while a step is left.
`--gateway <address>` checks another gateway.

### `aigw setup [claude-code|codex]...`

Writes the gateway into the settings of Claude Code and Codex: its address, and `aigw token` as the way to sign in.
Without a name it sets up the ones it finds on the machine.
It remembers what it wrote in `aigw/setup.json` below your settings directory: `~/Library/Application Support` on macOS, `~/.config` on Linux, or `$XDG_CONFIG_HOME` if that is set.
It changes only its own entries and keeps each file as it was beside it, with the ending `.bak`.
[Connect Claude Code and Codex](../getting-started/connect-a-client.md#what-setup-writes) shows the entries.

| Flag | Meaning |
|---|---|
| `-n`, `--dry-run` | Shows the lines that would change and writes nothing |
| `--remove` | Takes the gateway out of the files again and puts back what it replaced, such as an earlier `model_provider` |
| `--gateway <address>` | The gateway's address, if not the one you signed in for. Also `AIGW_GATEWAY` |
| `--other-models=false` | Doesn't add models that a program can't find by itself to its model picker |

The command asks the gateway for your models, so sign in first.
Only `--dry-run` together with `--gateway` works without a sign-in, and then leaves the rows for the model picker out of the preview.
A program that isn't on the machine is skipped unless you name it.

## Check the configuration

These read the file and need no running gateway.

| Command | Does |
|---|---|
| `aigw config validate` | Reports every problem in the file, and lists the groups its rules use. `--online` also asks the providers whether each model exists and where it runs |
| `aigw config resolve` | Asks the providers for model strings, prices and sizes, and writes the lock file next to the configuration. `--public` uses public price lists only, without a login. `--force` writes the file although something is missing |
| `aigw config diff <old configuration>` | Shows who gains or loses models, whose budget changes, and what runs elsewhere, compared with the configuration `--config` names |
| `aigw config schema` | Prints a JSON Schema of the file, for editors |
| `aigw models get [model]` | Without a configuration file, lists the models the gateway offers you; `--gateway` picks another gateway. With `--config`, lists the models of the file, where they run and who may use them. Also `aigw models list` |
| `aigw models explain <model>` | Shows where every value of a model comes from. `--upstream <name>` narrows it to one upstream |

## Work with policies

`aigw policy` is the [Sigil](https://github.com/spechtlabs/sigil) command line with the gateway's kinds and functions built in, so a policy behaves here as it does in the server.

| Command | Does |
|---|---|
| `aigw policy check [path...]` | Parses and type-checks the policies |
| `aigw policy test [path...]` | Runs the cases in the `*_test.yaml` files next to the policies. `--run <expression>` picks cases by name, `-v` lists every case |
| `aigw policy eval [path...]` | Evaluates one policy against an input from `--input` or stdin, and prints the decision with the conditions that led to it. `--policy <name>` picks the policy |

```bash
aigw policy check policies
aigw policy test policies
```

## Look at usage

### `aigw usage get [filter]`

Shows what you used and what it cost, with a total.
Also `aigw usage list`.

| Flag | Default | Meaning |
|---|---|---|
| `--by <dimensions>` | `model` | One or more of `user`, `group`, `model`, `upstream`, `client`, `session`, `day`, `hour`, separated by commas |
| `--since <duration>` | 30 days | How far to look back, such as `36h`, `7d` or `2w` |
| `--everyone` | | Counts all users. For viewers and admins |
| `--address <address>` | `AIGW_ADMIN_URL`, else what `aigw login` remembered | The admin role |

```bash
aigw usage get --by day,model --since 7d
aigw usage get 'model contains "opus" && cost > 5' --by session
aigw usage get 'side == "provider" && "bedrock" in tried' --everyone --since 1d --by day
```

`AIGW_TOKEN` replaces the session of `aigw login`, for pipelines.

### `aigw usage import`

Reads log lines from stdin and charges the requests in them that the shared state never saw.
It is for one case: Redis was away, and a replica died before it could settle what it had kept in memory.
Importing the same log twice changes nothing.

```bash
gcloud logging read 'jsonPayload.settlement:*' --format json | aigw usage import
```

### `aigw dashboard get`

Prints the gateway's Grafana dashboard, to import or to provision from a file.
`--format` names the tool the dashboard is for, and `grafana` is the only one so far.
[Watch the gateway](../guides/observe.md#get-the-dashboard) describes its rows.

## Compare versions

`aigw shadow` talks to the admin role, at `--address` or `AIGW_ADMIN_URL`, and needs an admin's session or `AIGW_TOKEN`.
[Roll out a new version](../guides/rollout.md) puts the three commands in order.

| Command | Does |
|---|---|
| `aigw shadow start --tag <name>` | Copies a share of real requests to the candidate that `shadow.candidates` lists under this tag. `--sample` sets the share, 10% by default, and `--for` how long, an hour by default |
| `aigw shadow start --policies <directory>` | Compares a directory of policies with the live ones, on every request. A run takes either `--tag` or `--policies`, never both |
| `aigw shadow report` | Shows how the candidate of the latest run differed. `--fail-on-diff` fails if there are differences or nothing was compared, and `--accept <types>` names the kinds you expect, such as `cost` |
| `aigw shadow stop` | Stops the current run early |

## Other commands

`aigw version` prints the version, the commit and the build date.
`aigw completion <shell>` prints a completion script for bash, zsh, fish or PowerShell.
