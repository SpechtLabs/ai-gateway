---
description: "File/type layout for cobra command packages under cmd/aigw — which of the two package shapes to use and how to split files within it"
paths:
  - cmd/aigw/**/*.go
---

# cmd/aigw command package layout

[The Go rules](go.md#cobra-commands) cover command behavior.
This rule defines the singleton and subject package layouts used by `aigw`.
Subjects keep per-verb files within one package.

## Tree

```text
cmd/aigw/
  main.go                 signal context, streams, build metadata, error display, exit code
  commands/
    root.go               NewRoot: the only place that composes commands
    options.go            root dependencies (deps / Option / resolveDeps)
    commands/
      serve/              singleton
      config/             subject
  internal/support/       helpers shared by commands only
  testing/                golden tests, with the ginkgo suite in e2e/
```

## Pick the shape by grammar role, not verb count

`commands/root.go` composes two kinds of top-level command:

- **Singleton** — a standalone root action with no noun/verb split: `login`, `logout`, `setup`, `status`, `run`, `token`, `serve`, `worker`, `admin`, `all`, `migrate`, `version`. Cobra adds `completion` and `help` itself.
- **Subject** — a noun in the subject-first grammar `aigw <subject> <verb>`: `config` (`validate`, `resolve`, `bundle`, `diff`, `schema`), `dashboard` (`get`), `mcp` (`get`, `connect`, `disconnect`, `headers`), `models` (`get`, `explain`), `policy` (`check`, `test`, `eval`), `shadow` (`start`, `report`, `stop`), `usage` (`get`, `explain`, `refusals`, `import`), `users` (`get`), `groups` (`get`).

Verb count does not decide this.
A subject with one verb is still a subject package, because a second verb could land there later.
Never collapse a subject into a singleton because it currently has one verb, and never give a singleton a structural parent it does not need.

`migrate` is the one singleton with a verb below it: `aigw migrate` acts, and `aigw migrate status` only reports.
Both live in its `command.go`. Do not copy this for a new command: give it a subject.

## Help groups

`NewRoot` puts every command into one of three groups from `support`, in the order a person meets them:

- `GroupUse` ("Use a gateway"): `login`, `logout`, `setup`, `status`, `run`, `token`, `mcp`, `models`, `usage`.
- `GroupOperate` ("Operate a gateway"): `config`, `dashboard`, `groups`, `policy`, `shadow`, `users`.
- `GroupRun` ("Run a gateway"): `serve`, `worker`, `admin`, `all`, `migrate`.

A command that reads no configuration file is wrapped in `support.Everyday`, which keeps `--config` out of its help.

## Verbs

Use the shared verb vocabulary so the grammar stays predictable:
`get` (list, or one by name), `describe`, `create`, `set` (patch fields), `delete`, plus the domain verbs listed above.
`list` and `ls` are aliases of `get`, `rm` is an alias of `delete`.

## Singleton package: `config` / `newConfig`

Two files only:

- `command.go` — `NewCommand(options ...Option) *cobra.Command` builds the `cobra.Command` directly (Use/Short/Long/Example/Args/flags/RunE). No `AddCommand`, with `migrate` as the exception above.
- `options.go` — unexported `config` struct, `type Option func(*config)`, `With*` setters, `newConfig(options ...Option) *config` resolving over production defaults.

Canonical: `commands/commands/version/{command,options}.go`.

## Subject package: `options` / `resolveOptions` + per-verb files

- `command.go` — `NewCommand(optionFunctions ...Option) *cobra.Command` is purely structural: resolve subject options, wrap the command in `support.Structural`, set Use/Short/Aliases, then only `cmd.AddCommand(new<Verb>Command(opts), ...)`. No RunE, no flags of its own, no per-verb logic. The help group is set in `NewRoot`, not here.
- `options.go` — unexported `options` struct holding only the immutable collaborators shared by every verb (the wired application, the sessions, the admin client), resolved by `resolveOptions`. Never flag-backed state: that belongs to the verb. A subject whose verbs share nothing, as `dashboard`, has no `options.go` and its `NewCommand` takes no options.
- `<verb>.go` per verb — `new<Verb>Command(opts *options) *cobra.Command` takes the already-resolved subject options, builds the verb's `cobra.Command`, and delegates to `run<Verb>`.
- A verb with one or two flags keeps them as local variables of `new<Verb>Command`. More than that live in a `<verb>Config` struct at the top of `<verb>.go`; split it into `<verb>_options.go` once it grows beyond a handful of fields.
- A verb holds no business logic. It reads flags, calls a brick from `pkg/` through the wiring in `internal/app`, and prints the result through `cmd/aigw/internal/support`.
- `serve`, `admin`, `worker`, and `all` only build their role from `internal/app` and run it until the context ends.
- `policy` hands its verbs to the Sigil CLI in `sigil.go`, which parses their flags and arguments itself.

Canonical: `commands/commands/config/{command,options,validate}.go`.

## What every command has

- An `Example`, and a `Long` wherever the `Short` leaves a first-time user with a question.
- An explicit `Args` validator from `support`: `support.NoArgs`, or `support.Args(least, most, what)`. Not cobra's own, whose errors carry no advice.
- Errors for a mistake in the command line come from `support.Usage`, so that the process exits with 2. Every other failure exits with 1.
- Text for people goes through `support.Emit`, which prints the data instead with `--output json`. Notes that are no result go to stderr through `support.Note`.

## Nested subjects

`aigw` has none today. If one appears, a subject that only groups other subjects keeps each child subject in its own sub-package below it, and its `command.go` adds the children's `NewCommand(...)` instead of verbs.
Every structural parent is wrapped in `support.Structural`, which shows the help when it is run alone and fails on an unknown verb with the nearest real one, so `aigw config bogus` fails instead of printing help and exiting 0.

## Tests

- New CLI behavior gets a row in `cmd/aigw/testing/golden_test.go` plus a golden under `testdata/`. The goldens are what pins the help, the output and the errors of every command.
- Logic that lives in `cmd/` gets a table-driven test next to it: `internal/support/support_test.go`, and `<verb>_test.go` in a command package, which drives the command through cobra with mocks from `pkg/`.
- Golden tests use `commands.WithSessions` and `commands.WithBrowser`, so that no test touches the keychain or opens a browser.

## Composition root

- Wire every subject and singleton only from `commands/root.go` (`NewRoot`) and `commands/options.go`. No other file constructs a subject or singleton command.
- Resolve the shared collaborators (the application, the sessions, the browser, the admin client) once in `NewRoot` and thread them down via options. A command loads the configuration file itself, when it runs, because most commands need none.
- Give each subject and singleton package a doc comment on its lead file stating what it does.
