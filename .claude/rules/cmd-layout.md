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
  main.go                 signal context, streams, build metadata, exit code
  commands/
    root.go               NewRoot: the only place that composes commands
    options.go            root dependencies (deps / Option / resolveDeps)
    commands/
      serve/              singleton
      config/             subject
  internal/               helpers shared by cmd/ only (support)
  testing/                golden tests and the ginkgo e2e suite
```

## Pick the shape by grammar role, not verb count

`commands/root.go` composes two kinds of top-level command:

- **Singleton** — a standalone root action with no noun/verb split: `serve`, `admin`, `worker`, `migrate` (which also has the verb `status`), `login`, `logout`, `token`, `version`, `completion`.
- **Subject** — a noun in the subject-first grammar `aigw <subject> <verb>`: `config` (`validate`, `resolve`, `diff`, `schema`), `models` (`get`, `explain`), `policy` (`check`, `test`, `eval`), `shadow` (`start`, `report`, `stop`), `usage` (`get`, `import`).

Verb count does not decide this.
A subject with one verb is still a subject package, because a second verb could land there later.
Never collapse a subject into a singleton because it currently has one verb, and never give a singleton a structural parent it does not need.

## Verbs

Use the shared verb vocabulary so the grammar stays predictable:
`get` (list, or one by name), `describe`, `create`, `set` (patch fields), `delete`, plus the domain verbs listed above.
`list` and `ls` are aliases of `get`, `rm` is an alias of `delete`.

## Singleton package: `config` / `newConfig`

Two files only:

- `command.go` — `NewCommand(options ...Option) *cobra.Command` builds the `cobra.Command` directly (Use/Short/Args/flags/RunE). No `AddCommand`.
- `options.go` — unexported `config` struct, `type Option func(*config)`, `With*` setters, `newConfig(options ...Option) *config` resolving over production defaults.

Canonical: `commands/commands/version/{command,options}.go`.

## Subject package: `options` / `resolveOptions` + per-verb files

- `command.go` — `NewCommand(optionFunctions ...Option) *cobra.Command` is purely structural: resolve subject options, set Use/Short/GroupID/Aliases, then only `cmd.AddCommand(new<Verb>Command(opts), ...)`. No RunE, no flags of its own, no per-verb logic.
- `options.go` — unexported `options` struct holding only the immutable collaborators shared by every verb (the wired application, help group). Never flag-backed state: that belongs to the verb.
- `<verb>.go` per verb — `new<Verb>Command(opts *options) *cobra.Command` takes the already-resolved subject options, builds the verb's `cobra.Command`, and delegates to `run<Verb>(cmd *cobra.Command, cfg *<verb>Config) error`.
- A verb's flag-backed fields live in a `<verb>Config` struct at the top of `<verb>.go`; split it into `<verb>_options.go` once it grows beyond a handful of fields.
- A verb holds no business logic. It reads flags, calls a brick from `pkg/` through the wiring in `internal/app`, and prints the result through `cmd/aigw/internal/support`.
- `serve`, `admin`, and `worker` only build their role from `internal/app` and run it until the context ends.

Canonical: `commands/commands/config/{command,options,validate}.go`.

## Nested subjects

`aigw` has none today. If one appears, a subject that only groups other subjects keeps each child subject in its own sub-package below it, and its `command.go` adds the children's `NewCommand(...)` instead of verbs.
Every structural parent gets `cobra.NoArgs` and a run that only shows its help, so `aigw config bogus` fails instead of printing help and exiting 0.

## Tests

- `<verb>_test.go` mirrors `<verb>.go` and drives the command through cobra with mocks from `pkg/`.
- New CLI behavior gets a row in `cmd/aigw/testing/golden_test.go` plus a golden under `testdata/`.

## Composition root

- Wire every subject and singleton only from `commands/root.go` (`NewRoot`) and `commands/options.go`. No other file constructs a subject or singleton command.
- Load shared data (configuration, logger, application) once in `NewRoot` and thread it down via options.
- Give each subject and singleton package a doc comment on its lead file stating what it does.
