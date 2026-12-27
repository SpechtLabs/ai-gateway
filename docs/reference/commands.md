---
title: Commands
icon: mdi:console
---

Every command of `aigw`, with its arguments, its flags and what it prints.
`aigw <command> --help` prints the same for the version you run.

| Group | Commands |
|---|---|
| [Run a gateway](#run-the-gateway) | `serve`, `worker`, `admin`, `all`, `migrate` |
| [Use a gateway](#sign-in) | `login`, `token`, `logout`, `status`, `setup`, `run`, `models`, `usage`, `mcp` |
| [Operate a gateway](#check-the-configuration) | `config`, `policy`, `dashboard`, `shadow`, `users`, `groups` |
| [Other](#other-commands) | `version`, `completion`, `help` |

These flags work with every command:

| Flag | Default | Meaning |
|---|---|---|
| `--config <file>` | `AIGW_CONFIG`, else `aigw.yaml` | The configuration: a path, or `gs://bucket/object#generation` |
| `-o`, `--output <format>` | `text` | `json` prints data without decoration, for scripts. `aigw usage get` also takes `statusline`. A format a command doesn't have is refused with exit code 2 and the list of the ones it has |
| `-h`, `--help` | | Prints the help of the command |

An error is printed once, with what to do about it and the cause after `because:`, and the command exits with a status other than 0.
A mistake in the command itself, such as an unknown flag, exits with 2; every other failure exits with 1.

## Run the gateway

Each of these runs one role until it is stopped, and reads the configuration.
[The parts and what each one does](../understanding/architecture.md) explains the roles.

| Command | Does | Port |
|---|---|---|
| `aigw serve` | Answers inference requests | 8080 |
| `aigw worker` | Stores usage, fetches proofs of zero data retention, reloads limits and policies, settles the requests of dead replicas | 8081 |
| `aigw admin` | Serves the web UI and the usage API | 8082 |
| `aigw migrate` | Brings the database up to date, and ends. Run it before a new version starts. `-n`, `--dry-run` only says what it would do | none |
| `aigw migrate status` | Shows which changes the database has, which it needs, and which indexes are still being built | none |
| `aigw all` | Runs the three roles in one process, for a trial or a small team. `--migrate` brings the database up to date first | 8080 |

### `aigw all`

One process answers inference requests, serves the web UI and the usage API, and runs the jobs of the worker.
It listens on `server.listen` alone: `/ui/`, `/api/` and `/auth/` go to the web UI, every other path to the inference API, and `/readyz` says yes once both can answer.
`admin.listen` and `worker.listen` are not used.
[One process](../guides/deploy/google-cloud.md#one-process) says when that is enough and when it isn't.

With `--migrate` the process brings the database up to date before it answers, with the lock of `aigw migrate`: of two instances that start together, the second waits for the first and then finds nothing to do.
The process has one login at Postgres, `store.postgres.username`, so with `--migrate` that login has to own the tables.

When it is told to stop, it finishes in this order: it reports not ready, lets open streams end within `server.drainTimeout`, settles what they cost, waits up to five seconds until the jobs have stored those usage events, and closes its connections.
Logs, traces and metrics keep the names of the three roles in `role` and `aigw.role`, so dashboards and alerts built for three services still fit, and `/metrics` has the metrics of all three.

## Sign in

### `aigw login [gateway]`

Asks the gateway where to sign in, opens the browser, and keeps the session in the keychain of the operating system.
The app at the issuer needs `http://localhost:8765/callback` as a redirect address.
Without an address, it signs in again at the gateway of the last sign-in.
`--device` signs in on a machine without a browser: it prints a short code and an address, and you finish on your phone or another computer. It needs an identity provider with the device code flow (`device_authorization_endpoint` in its discovery document).
`--no-browser` is for an identity provider without that flow: it prints the address to open on another machine and asks you to paste the address the browser ends on.
On a machine without a keychain the session is kept in `$XDG_STATE_HOME/aigw/session.json`, by default `~/.local/state/aigw/session.json`, with the mode `0600`, and the command says so. [Sign in without a browser or a keychain](../guides/use/headless.md) explains the trade.

| Flag | Environment variable | Meaning |
|---|---|---|
| `--device` | | Sign in with a code on another device |
| `--no-browser` | | Print the address and open no browser |
| `--issuer <address>` | `AIGW_LOGIN_ISSUER` | Sign in here, in place of what the gateway says |
| `--client-id <id>` | `AIGW_LOGIN_CLIENT_ID` | The app at the issuer |
| `--scope <scopes>` | | Scopes to request. Default: `openid`, `email`, `profile`, `offline_access` |
| `--token access\|id` | `AIGW_LOGIN_TOKEN` | Which token to send to the gateway. `id` is for issuers whose access tokens aren't JWTs, such as tsidp |
| | `AIGW_LOGIN_CLIENT_SECRET` | For an issuer that demands a client secret |
| | `AIGW_GATEWAY` | The gateway's address, if not on the command line |

```bash
aigw login https://ai.example.com
aigw login https://ai.example.com --device
aigw login --issuer https://login.example.com --client-id 1234
```

### `aigw token`

Prints a token for the gateway on stdout, and renews it first if it is about to expire.
Coding agents run this command whenever they need a token; `aigw setup` writes it into their settings.
With `-o json` the answer also has `expiresAt`.
`--helper opencode` prints what the command of an OpenCode identity reads: one line of JSON with `token` and `expires_at`.
The token is a secret: until it ends, it lets anyone act as you at the gateway.

### `aigw logout`

Removes the session from the keychain, or deletes the session file on a machine without a keychain.
Your coding agents stay connected to the gateway; `aigw setup --remove` disconnects them.

### `aigw status`

Shows the sign-in, the gateway and your coding agents, each with the command that fixes what is missing.
It exits with 1 while a step is left, and with 0 when there are only notes: things worth knowing that keep nothing from working, such as Codex needing its model named when the gateway has no HTTPS.
With `-o json`, `problems` and `notes` list the two kinds, and each program carries its `findings` with a `severity` of `problem` or `note`.
`--gateway <address>` checks another gateway.
A program that is on the machine and not connected is a problem while none is connected, and a note once another one is.
A program whose model list is behind the gateway's is `connected, but not up to date`, which `aigw setup` fixes.
A file that an older `aigw` wrote and that differs in nothing but the version in its `X-Aigw-Setup` header is connected.
One that lacks only the header, because the `aigw` that wrote it knew none, is connected with a note.

### `aigw setup [program]...`

Writes the gateway into the settings of your coding agents: `claude-code`, `codex`, `opencode`, `kilo`, `pi` and `zed`.
Each file gets the gateway's address and a way to sign in that renews itself, and never a token.
Claude Code, Codex, OpenCode and Pi run `aigw token`; Kilo Code and Zed can't run a command, read the token from `AIGW_API_KEY` (Zed also from `AIGW_CLAUDE_API_KEY`), and are started with `aigw run`.
OpenCode, Kilo Code, Pi and Zed are also told [which API each model is used through](client-setup.md), from the `formats` the gateway lists for it.
OpenCode, Kilo Code, Pi and Zed also get the list of the models you may use, with the context window and the output limit where the gateway names them.
Claude Code, Codex and OpenCode also get an entry for each of [the gateway's MCP servers](../guides/use/mcp.md) you may use, named `aigw-<server>`, which gets its header from `aigw mcp headers` or from the identity that runs `aigw token`.
Claude Code keeps them in `~/.claude.json`, the others in the same file.
Kilo Code, Pi and Zed can't run a command for that header and get none, which the command says in one line.
Without a name it sets up the ones it finds on the machine.
It remembers what it wrote in `aigw/setup.json` below your settings directory: `~/Library/Application Support` on macOS, `~/.config` on Linux, or `$XDG_CONFIG_HOME` if that is set.
It changes only its own entries, keeps comments and commas after a last member where a program allows them, and keeps each file as it was beside it, with the ending `.bak`.
[What setup writes](client-setup.md) shows the entries.

| Flag | Meaning |
|---|---|
| `-n`, `--dry-run` | Shows the lines that would change and writes nothing |
| `--remove` | Takes the gateway out of the files again and puts back what it replaced, such as an earlier `model_provider` |
| `--gateway <address>` | The gateway's address, if not the one you signed in for. Also `AIGW_GATEWAY` |
| `--other-models=false` | Doesn't write the models that a program can't find by itself into its file |
| `--env` | Prints the variables for any other program as lines for your shell, `export` or, in fish, `set -gx`, and writes nothing |

The command asks the gateway for your models, so sign in first.
Only `--dry-run` together with `--gateway` works without a sign-in, and then leaves the models out of the preview.
It asks for your MCP servers too.
Without a sign-in the entries for MCP servers stay as they are.
They also stay when the gateway doesn't answer that question, and the command says so.
A later run removes the entry of a server that left your list.
`--remove` takes all of them out.
With `-o json`, the file with Claude Code's MCP servers is an item of its own with `mcpServers` set to `true` and without `content`.
A program that isn't on the machine is skipped unless you name it.

Under each program the command lists what it noticed beside the file: a `problem` keeps the program from using the gateway, such as `ANTHROPIC_API_KEY` in your shell, and a `note` doesn't.
A key for another gateway in Claude Code's settings is taken out, said once, and put back by `--remove`.
The diff of `--dry-run` hides the value of every line that holds a credential, and so does `content` with `-o json`, which is the rest of the file word for word: a key another tool keeps there shows as `<hidden>`, so the output can go into a log.
What is hidden is the value of a key whose name ends in `token`, `key`, `secret`, `password`, `authorization` or `headers`; a value that only names a variable or a command, such as `{env:AIGW_API_KEY}`, stays readable, and so does a line of headers that holds nothing but the gateway's own.

Every program gets the header `X-Aigw-Setup: aigw/<version>` with the version of this `aigw`, which [a policy of the kind `GatewayRequest`](policies/gateway-request.md) reads as `setup.tool` and `setup.version`.
When that version is all that differs from what the command would write, it writes the new one, keeps the copy of the file as it was before, and reports the file as unchanged: `changed` is `false` and `refreshed` is `true` with `-o json`.

### `aigw run [--] program [argument]...`

Starts a program with a fresh token in `AIGW_API_KEY` and in `AIGW_CLAUDE_API_KEY`, the second being the name Zed gives its provider for the Messages API, and with nothing else changed, for the programs that read their key from the environment and can't run a command: Kilo Code and Zed.
What follows the program's name belongs to the program, flags included.
On Linux and macOS the program takes the place of `aigw`, so the terminal, the signals and the exit code are its own.
The program keeps the token it started with; when the gateway answers 401, close it and start it the same way again.

```bash
aigw run -- zed
aigw run -- kilo --model aigw/claude-opus-5-5
```

## Check the configuration

These read the file and need no running gateway.

| Command | Does |
|---|---|
| `aigw config validate` | Reports every problem in the file, asks the policies the file names about every model, MCP server and budget, and lists the groups it asked for. A rule that names an upstream or a budget the file doesn't have is an error, and so are a grant with a malformed pattern, a `serve` that ends in a name `models` doesn't have, a loop of names or a chain of more than four that starts at a name under `models`, and a rule for an MCP server that names another sign-in than the configured one. A model that no rule routes, a pair of formats that no rule names, a name in a grant that fits no model or MCP server, and an MCP server that no rule grants are warnings. It exits with 1 on an error. `--group` names a further group to ask for. `--online` also asks the providers whether each model exists and where it runs |
| `aigw config resolve` | Asks the providers for model strings, prices and sizes, and writes the lock file next to the configuration. `--public` uses public price lists only, without a login. `--force` writes the file although something is missing |
| `aigw config bundle` | Checks the configuration and prints it with its lock file as one file, for a gateway that reads its configuration from a bucket |
| `aigw config diff <old configuration>` | Shows who gains or loses models, whose budget changes, and what runs elsewhere, under another retention or at another price, compared with the configuration `--config` names and its policies. `--old-policies` names the older policies if the older configuration doesn't, and `--group` adds a group to compare for |
| `aigw config schema` | Prints a JSON Schema of the file, for editors. Every key has its description, its default if it has one, and its allowed values if they are fixed, all taken from the code. A value with a short form, such as a limit that is an amount or `unlimited`, is described in each form, and `${NAME}` is accepted wherever a value is no text |
| `aigw models get [model]` | Without a configuration file, lists the models the gateway offers you; `--gateway`, or `AIGW_GATEWAY`, picks another gateway. With `--config`, lists the models of the file, where they run and who may use them by the rules of its policies. Also `aigw models list` and `aigw models ls` |
| `aigw models explain <model>` | Shows where every value of a model comes from. The lines `route` and `access` name the rule as `policies (file:line, reason)`. `--upstream <name>` narrows it to one upstream |

An editor with the YAML language server shows the descriptions and marks unknown keys once the file names the schema in its first line:

```bash
aigw config schema > aigw.schema.json
```

```yaml
# yaml-language-server: $schema=./aigw.schema.json
development: false
```

## Work with policies

`aigw policy` is the [Sigil](https://github.com/spechtlabs/sigil) command line with the gateway's kinds and functions built in, so a policy behaves here as it does in the server.
It knows the [eight kinds](policies/index.md#the-kinds) and reads every `.sigil` file below the paths you give it, whatever the layout.
The flags of `aigw` don't apply to these commands: `--config` is Sigil's own configuration file here.

| Command | Does |
|---|---|
| `aigw policy check [path...]` | Parses and type-checks every policy and module, compiles them, and reports lints |
| `aigw policy test [path...]` | Runs the cases in the `*_test.yaml` files next to the policies |
| `aigw policy eval [path...]` | Evaluates a policy against an input and prints every decision with the conditions that led to it. Also `aigw policy evaluate` |
| `aigw policy explain [path...]` | Lists the decisions a policy can make, each with its conditions, with every invoked policy written out |
| `aigw policy pack <directory>` | Compiles every policy of a directory and writes them as one zip file for the setting `policies`. The same policies always give the same file, and test files stay out |

| Flag | Of | Meaning |
|---|---|---|
| `--config <file>` | `check`, `eval`, `explain`, `test` | Sigil's configuration file with kind files, trusted paths, requirements and lint levels. Without it, the nearest `sigil.yaml`, `sigil.json` or `sigil.toml` |
| `-k`, `--kind <file>` | `check`, `eval`, `explain`, `test` | A kind file the paths don't hold. Repeatable. The gateway's eight kinds are built in |
| `-p`, `--policy <name>` | `check`, `eval`, `explain` | For `eval`, the one policy to evaluate, required when the paths hold more than one and `--roots` isn't set. For `check` and `explain`, a name or a pattern such as `'gateway.*'` |
| `--roots <kind>` | `check`, `eval` | `check` looks only at the policies of this kind and what they use. `eval` evaluates all policies of the kind together, as the gateway does |
| `--require <policy>` | `check` | A policy that every checked policy must invoke unconditionally. Repeatable |
| `--trusted <path>` | `check` | A file or directory read as trusted: no other document may take a name it defines, and the `--require` policies must come from it. Repeatable |
| `-i`, `--input <file>` | `eval` | The input as JSON or YAML, or `-` for stdin. Without it, stdin when that isn't a terminal |
| `--stub <name>=<value>` | `eval` | Makes the host function `name` return the value, whatever its arguments. Repeatable, applied after `--stubs` |
| `--stubs <file>` | `eval` | A YAML or JSON file of such stubs, keyed by function name |
| `--run <expression>` | `test` | Only the cases whose name matches this regular expression |
| `-v`, `--verbose` | `test` | Lists every case, not only the ones that fail |
| `--out <file>` | `pack` | The file to write. Default: `policies.zip` |

```bash
aigw policy check policies
aigw policy test policies
aigw policy eval --policy gateway.models --input model.json policies
aigw policy eval --roots GatewayAccess --input person.json policies
aigw policy pack policies --out build/policies.zip
```

The input of `eval` is a JSON or YAML object with one key per input of the kind, such as `{"user": {"groups": ["engineering"]}, "model": {"name": "claude-fable-5-2"}}`.
A key the kind doesn't have is an error, and a missing one reads as empty.
[Check, test and explain rules](../guides/policies/test.md) shows the output.

## Look at usage

### `aigw usage get [filter]`

Shows what you used and what it cost, with a total.
Also `aigw usage list` and `aigw usage ls`.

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

`-o statusline` prints one line for the status line of a coding agent, from your budgets and not from the usage: what you spent of the budget that is closest to its limit, and when it starts over.
It asks the gateway at most once in three minutes, keeps the answer in `aigw/statusline.json` below your cache directory (`~/Library/Caches` on macOS; `$XDG_CACHE_HOME`, else `~/.cache`, on Linux), and prints nothing with exit code 0 while you are signed out or the gateway doesn't answer.
[Show your budget in the status line](../guides/use/status-line.md) shows how to put it into Claude Code.

### `aigw usage explain <request ID>`

Shows what the gateway decided about one request, in the order it happened:

- which model the name meant, and what let you use it
- every provider of the route, with whether it was called, skipped or never needed, and why
- every call, with its status, its times and what the gateway did after it
- what the gateway changed in the request
- what the request held back from each budget, and what it was charged in the end

The request ID is in the `X-Aigw-Request-Id` header of every answer and in the web UI.
You can look at your own requests.
Viewers and admins can look at everyone's.
A request that a rule forbade anybody to store says so.
A request the gateway refused shows why, with the status and the error code the program got.
A request from before the gateway kept its decisions shows its calls only.

```bash
aigw usage explain 019b76da-a800-7a1a-8000-0000000000a1
aigw usage explain 019b76da-a800-7a1a-8000-0000000000a1 --output json
```

`--output json` prints the `Decision` of [the API](api.md).
`--address <address>` names the admin role, if not `AIGW_ADMIN_URL` or the one `aigw login` remembered.

### `aigw usage refusals`

Lists the requests the gateway refused before it called a provider, the newest first, with the reason of each.
Such a request has no usage, so `aigw usage get` doesn't count it.
You see your own.
Viewers and admins see everybody's.

| Flag | Default | Meaning |
|---|---|---|
| `--since <duration>` | 1 day | How far to look back, such as `36h`, `7d` or `2w` |
| `--limit <number>` | 50 | How many to show at most |
| `--user <ID>` | | Those of one person. For viewers and admins |
| `--address <address>` | `AIGW_ADMIN_URL`, else what `aigw login` remembered | The admin role |

```bash
aigw usage refusals
aigw usage refusals --since 7d --limit 200
```

The gateway records the first six refusals of a person in a minute and counts the rest.
`+N` behind a reason and the last line say how many it left out.
A request without a valid token is never listed.
`aigw usage explain <request ID>` says more about one of them.

### `aigw usage import`

Reads log lines from stdin and charges the requests in them that the shared state never saw.
It is for one case: Redis was away, and a replica died before it could settle what it had kept in memory.
Importing the same log twice changes nothing.
Requests that ended more than a week ago are left out, and the command says how many: Redis remembers for about a week which of them it has charged.

```bash
gcloud logging read 'jsonPayload.settlement:*' --format json | aigw usage import
```

### `aigw dashboard get`

Prints the gateway's Grafana dashboard, to import or to provision from a file.
`--format` names the tool the dashboard is for, and `grafana` is the only one so far.
[Watch the gateway](../guides/operate/observe.md#get-the-dashboard) describes its rows.

## Compare versions

`aigw shadow` talks to the admin role, at `--address` or `AIGW_ADMIN_URL`, and needs an admin's session or `AIGW_TOKEN`.
[Roll out a new version](../guides/deploy/rollout.md) puts the three commands in order.

| Command | Does |
|---|---|
| `aigw shadow start --tag <name>` | Copies a share of real requests to the candidate that `shadow.candidates` lists under this tag. `--sample` sets the share, 10% by default, and `--for` how long, such as `30m` or `2h`, an hour by default |
| `aigw shadow start --policies <directory>` | Compares a directory of policies with the live ones, on every request. A run takes either `--tag` or `--policies`, never both |
| `aigw shadow report` | Shows how the candidate of the latest run differed. `--fail-on-diff` fails if there are differences or nothing was compared, and `--accept <types>` names the kinds you expect, such as `cost` |
| `aigw shadow stop` | Stops the current run early |

## Look at people and groups

`aigw users` and `aigw groups` ask the admin role, at `--address` or `AIGW_ADMIN_URL`, and need the session or the `AIGW_TOKEN` of a viewer or an admin.

| Command | Does |
|---|---|
| `aigw users get` | Lists the people the gateway knows: who sent a request, and who the identity provider sent by SCIM. `--search <text>` narrows it down by name, ID, user name, external ID or email |
| `aigw users get <user>` | Shows one person: whether they are active and blocked, their groups, and when the identity provider last changed them |
| `aigw groups get` | Lists the groups rules can name, with their source, their members, and the places that name them: keys of the configuration, and rules of the policies as kind and `file:line` |
| `aigw groups get <group>` | Shows one group and the people in it. Name it by its ID, by the ID the identity provider has for it, or by its name |

`list`, `ls` and `show` are other names for `get`, so `aigw users list` and `aigw groups show engineering` work too.
[The API reference](api.md#people-and-groups) explains the sources and the IDs.

## Use MCP servers

`aigw mcp` asks the admin role too, at `--address` or `AIGW_ADMIN_URL`, as the person who is signed in.
Everyone may use it: it only shows and changes the caller's own sign-ins.
[Let people sign in to a server as themselves](../guides/mcp/sign-in.md) explains what a sign-in at a server is.

| Command | Does |
|---|---|
| `aigw mcp get` | Lists the MCP servers you can use, the address a coding agent connects to, and whether you are connected: `ready`, `connected`, `not connected` or `sign-in ended`. Also `aigw mcp list`, `ls` and `status` |
| `aigw mcp connect <server>` | Prints the address of the server's sign-in page, opens it in the browser and waits until the gateway has your sign-in. `--no-browser` only prints the address, and `--no-wait` returns at once |
| `aigw mcp disconnect [server]` | Deletes your sign-in at the gateway and asks the server to stop accepting it. Says whether the server did. With `--user <id>`, admins [cut somebody else off](../guides/mcp/audit.md), from one server or from all of them without a server, and `--reason <text>` goes into the audit log |
| `aigw mcp review <server> [tool]` | Shows [the tools a server offers](../guides/mcp/approve-tools.md) and which are approved. With a tool, the whole definition, and both forms of a changed one. `--check` asks the server now. Needs the viewer role, `--check` the admin role |
| `aigw mcp approve <server> [tool...]` | Lets people use tools in the form the server offers now. `name@hash` approves exactly the definition with that hash, and `--all` everything that waits. Needs the admin role |
| `aigw mcp revoke <server> <tool>` | Takes a tool away from everyone within seconds. Needs the admin role |
| `aigw mcp calls [server]` | Lists [the calls of MCP tools](../guides/mcp/audit.md), the newest first, with what the gateway decided about each. `--decision`, `--tool`, `--session`, `--user`, `--since` (1 day by default) and `--limit` (50 by default) narrow it. You see your own; viewers and admins see everybody's |
| `aigw mcp switches` | Shows [what is switched off](../guides/mcp/audit.md) about MCP, since when, by whom and why, and how many people are signed in at each server. Needs the viewer role |
| `aigw mcp off --reason <text>` | Refuses every MCP request on every replica within 2 seconds and closes the open ones. Models are not affected. Needs the admin role |
| `aigw mcp on` | Ends that. Servers that are off by themselves stay off |
| `aigw mcp disable <server> --reason <text>` | Switches one server off for everyone. `--disconnect` also deletes everyone's sign-in there. Needs the admin role |
| `aigw mcp enable <server>` | Switches the server on again |
| `aigw mcp sessions` | Lists the sessions of MCP clients that called a tool in the last 24 hours. Needs the viewer role |
| `aigw mcp end <session>` | Ends one session: closes what it has open and stops accepting its ID. `--reason` goes into the audit log. Needs the admin role |
| `aigw mcp programs` | Lists [the programs you allowed](../guides/mcp/sign-in.md) to use an MCP server in your name. `--user` shows somebody else's and needs the viewer role |
| `aigw mcp forget <id>` | Takes one of them away: what the program holds stops working within seconds. Admins take away anybody's |
| `aigw mcp managed-settings` | Prints the settings that keep a coding agent to the gateway's MCP servers, for device management: `--client claude-code`, which is the default, `copilot` or `codex`. `--provide` adds the servers themselves for Claude Code. `--gateway` is the address the programs use, if not the one you signed in for |
| `aigw mcp connections [server]` | Lists who has a sign-in at MCP servers, without any token. Needs the viewer role |
| `aigw mcp headers` | Prints the header that signs a coding agent in to the gateway's MCP servers, as a JSON object. It is a secret |

The address of `aigw mcp connect` works once and for ten minutes.
After the sign-in the browser returns to the gateway's web UI, where you have to be signed in as the same person.

## Other commands

`aigw version` prints the version, the commit and the build date, and `aigw --version` the version alone.
`aigw completion <shell>` prints a completion script for bash, zsh, fish or PowerShell.
