---
description: "Go conventions used by ai-gateway and its custom linter"
paths:
  - "**/*.go"
---

# Go code standards

ai-gateway is linted by a `custom-gcl` binary with the `golint-sl` plugin baked in, built from `.custom-gcl.yml`.
Run `mise run lint`; a plain `golangci-lint` binary cannot load the plugin.

## Toolchain and dependencies

- Use the Go version pinned in `.mise.toml`. Install every tool through mise and run the `mise run <task>` targets; CI runs exactly the same targets.
- Prefer the standard library. Add a dependency only when it removes meaningful implementation or maintenance work.
- Keep `go.mod` and `go.sum` tidy after dependency changes.
- HTTP servers use the standard library's `net/http` and its `ServeMux`. No web framework.

## Architecture: bricks, manual, model

Think of Lego.

- `pkg/` holds **all the bricks**: every reusable building block, one package per domain. Roughly 90% of the code lives here, even code that would traditionally sit in `internal/`, so the gateway stays extensible.
- `internal/` is the **instruction manual**: it only wires bricks from `pkg/` together, one function per role (`serve`, `admin`, `worker`). It defines no new bricks. When in doubt, the code belongs in `pkg/`.
- `cmd/` is **building the model**: `cmd/aigw/commands` exposes the wiring as cobra commands, `cmd/aigw/internal` holds helpers shared by commands only, `cmd/aigw/testing` holds the golden and e2e suites. `cmd/aigw-mock` is the fake provider server.
- `api/` holds the gateway's own API definitions: the usage API types, the OpenAPI document, and the generated JSON schema of the config file. Provider wire formats are bricks and live in `pkg/protocol`.

Dependencies point one way: `cmd/` → `internal/` → `pkg/` → `api/`.
Packages under `pkg/` never import `internal/` or `cmd/`; `depguard` enforces it.

Group packages by domain, not by technical function, and do not be afraid to nest.
Packages that belong to the same functional domain share a parent package even when they share no interface (`pkg/provider/bedrock`, `pkg/provider/foundry`, `pkg/guard/retention`, `pkg/routing/quota`).
A new package goes below an existing domain if it fits one. A new top-level domain in `pkg/` needs a reason.

### Interface packages

Interfaces are declared **at definition time**, next to the thing they abstract, not at the consumer.
A domain with a seam uses this layout:

```text
pkg/state/
  interface.go     the interface and the types it speaks
  redis/           the real implementation
  stateotel/       the same interface, wrapped with OpenTelemetry spans
  mocks/           the hand-written mock
```

- `interface.go` owns the contract and its doc comments.
- Every implementation and mock carries `var _ pkg.Interface = (*Impl)(nil)`.
- Decorators (`*otel`) wrap an implementation of the same interface, so callers choose instrumented or bare.
- Constructors of implementations return the concrete type; the wiring in `internal/` assigns it to the interface.

A new provider is a sibling package under `pkg/provider/`, a new client format a sibling under `pkg/protocol/`.

### Request path

The code that runs for every inference request has rules of its own:

- Deciding is separate from acting. `pkg/gateway/decide` does no I/O beyond the one start call and returns a decision as data. `pkg/gateway/execute` carries it out. Shadow mode depends on this split.
- No Postgres on the request path. The `serve` role never gets a Postgres login, and `depguard` forbids `pkg/gateway` and `pkg/routing` from importing `pkg/store`.
- Every provider call goes through `pkg/provider`'s guarded client, which takes the retention and residency decision as an argument. There is no other way to call a provider.
- Same-format requests forward the original bytes. Never decode and re-encode a body to change one field.
- Whatever rewrites a conversation must produce the same bytes for the same input on every turn. Test that with the conversation's earlier turns.
- Release the request body once the first byte has reached the client.
- A change on this path comes with a benchmark next to it.

## Error handling

- **Return `humane.Error`** (`github.com/sierrasoftworks/humane-errors-go`, always aliased `humane`) from every exported function that can fail.
- Required standard-library and framework signatures (`RunE`, `io.Writer`, `http.Handler`) may return plain `error`.
- Construct as `humane.New(<problem>, <advice…>)`: the problem is a capitalized full sentence ending in `.`; the advice is one or more imperative sentences telling the user how to diagnose or resolve it. Never return an error without advice.
- **Wrap at every abstraction boundary** with `humane.Wrap` and fresh advice for that layer. Do not use `%w`.
- Model failure modes that callers match on as typed errors in `errors.go`, not as exported `errors.New` sentinels.
- Errors for inference clients are written in the client's own format by `pkg/protocol`. They name the problem and the next step, and never contain internal names, upstream credentials, or another user's data.
- Quote identifiers with `%q`; put shell commands in backticks.
- Name error variables distinctly (`loadErr`, `writeErr`) whenever more than one is in scope.

## Functional options and constructors

- Dependency injection uses functional options: `New(required…, options ...Option) *T`, `type Option func(*options)`, one `With<Noun>` setter per field. No long parameter lists.
- `With*` setters assign exactly one field and never return an error.
- One resolver applies options, fills production defaults, and validates.
- `New*` returns the value, never `(T, error)`; defer construction failures to first use. Long-running parts have a `Start(ctx) humane.Error` that fails before the replica reports ready.
- Cobra commands follow the same shape: `NewCommand(options ...Option) *cobra.Command`.

## Context, concurrency, safety

- `ctx context.Context` is always parameter zero on every method that does I/O. Never store it in a struct. In cobra leaves use `cmd.Context()`.
- Bound every network call with a timeout defined as a named constant or a config value. Streams have a first-byte timeout and an idle timeout instead of one for the whole call.
- Goroutines must have an exit condition tied to `ctx.Done()`.
- Library code never panics. Close every resource with `defer` right after the error check.
- **No `init()`. No package-level mutable state.** Package `var`s are immutable tables only.
- Abstract `time.Now()` behind an injected clock wherever output, budgets, quotas, or token expiry depend on it, so tests stay deterministic.
- Iterate maps in sorted order wherever order can reach output.
- Secrets never appear in argv, stdout, logs, traces, or generated files. `aigw login` keeps its credentials in the OS keychain. Provider credentials are short-lived and come from `pkg/credential` for every request; nothing else caches them.
- Money is an integer number of millionths of a US dollar. Never use floats for cost, budgets, or quotas.

## Style

- Modern Go, and **no generics** in project code unless a standard-library helper (`slices`, `maps`) needs them at the call site. No `interface{}`: use `any`.
- Receivers are named after the type, spelled out (`client`, `catalog`), never one letter.
- Doc-comment every exported symbol and every exported field of a data contract.
- Model enums as a named string type with typed constants.
- Keyed struct literals only. Guard clauses over nested if/else.
- Every `//nolint` names specific rules and carries a reason.
- `gofmt` + `goimports`, imports in three blocks: stdlib / third-party / `github.com/spechtlabs/ai-gateway/...`. US spelling.

## Logging and output

- Servers log JSON to stdout through an injected `otelzap` logger, so that every line carries its trace ID. One event per request, with the facts as fields, instead of many small lines.
- **Never log or trace prompts, responses, tool arguments, or secrets.** Content may reach telemetry only through `pkg/telemetry/content`, which applies the configured mode. A test sends marker strings through every path and fails if one shows up.
- CLI commands write to `cmd.OutOrStdout()` / `cmd.ErrOrStderr()` through `cmd/aigw/internal/support`. Never `fmt.Print*` to process streams.
- Human-readable and machine-readable output are separate contracts. `--output json|yaml` on stdout contains no decoration, hints, or color.

## Cobra commands

- Follow [the command layout rule](cmd-layout.md). Grammar is `aigw <subject> <verb>`.
- `NewCommand` returns a fresh, independent command every call.
- `main.go` owns the signal context, process streams, build metadata, final error display, and the exit code.
- Set `SilenceErrors` and `SilenceUsage` on the root. Render each error once, with its advice.
- Use `RunE` and return errors. Handlers never call `os.Exit`.
- Set an explicit `Args` validator on every executable leaf.
- Persistent flags (`--config`, `--output`) live on the root.

## Testing

- **Unit tests are table-driven, xunit style**, with the standard library: `cases := []struct{ name string; … }`, `t.Run(tc.name, …)`.
- **Golden tests** pin wire formats and command output. `pkg/protocol` and `pkg/translate` keep recorded requests and streams under `testdata/`; commands keep goldens under `cmd/aigw/testing/testdata/`. Seed with `-update`. Never run `-update` to make a failing golden pass without checking that the change is intended. Recordings contain no real prompts, names, or account IDs.
- **End-to-end tests are a Ginkgo suite** in `cmd/aigw/testing/e2e`, run against the fake providers with Redis, Postgres, and three `serve` replicas in docker compose (`mise run e2e`).
- **Failure tests** belong to the e2e suite: killing replicas, emptying Redis, stopping Postgres, filling a quota.
- Redis scripts are tested against a real Valkey, not against a fake.
- **Mocks are hand-written** in the domain's `mocks/` package, one file per interface, with `XFunc` overrides and recorded calls.
- Keep automated tests offline and independent of developer credentials and the home directory.
- Test command behavior by constructing a command, setting its arguments and streams, and executing it. Do not call `RunE` directly.
- The suite must pass `-race -shuffle=on`.

## Verification

- `mise run fmt` — format.
- `mise run lint` — custom golangci-lint with golint-sl.
- `mise run test` — unit and golden tests with the race detector.
- `mise run bench` — benchmarks of the request path.
- `mise run e2e` — Ginkgo suite against the docker compose stack.
- `mise run check` — everything CI runs.
