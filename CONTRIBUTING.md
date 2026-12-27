# Contributing to ai-gateway

The binding conventions are in `.claude/rules/`: [Go](.claude/rules/go.md), [command layout](.claude/rules/cmd-layout.md) and [Markdown](.claude/rules/markdown.md).
The design and its reasons are in [Design decisions](docs/project/design.md), and what comes next in [the roadmap](docs/roadmap.yml).
Read the Go rules before a larger change; the linter enforces most of them.

## Set up

[mise](https://mise.jdx.dev/) installs every tool at the version in `.mise.toml`.
Don't install them any other way, because CI runs the same versions through the same tasks.

```bash
git clone https://github.com/SpechtLabs/ai-gateway.git
cd ai-gateway
mise install
mise run check
```

You need Docker for the local stack and the end-to-end tests.
[Local development](docs/guides/develop/local-stack.md) explains the stack.

To run the formatters and linters on every commit:

```bash
pre-commit install
```

## Run the checks

`mise tasks` lists everything.

| Task | Does |
|---|---|
| `mise run check` | Everything CI runs on a pull request, except the end-to-end tests |
| `mise run fmt` | Formats the Go sources |
| `mise run lint` | Runs golangci-lint with the golint-sl plugin |
| `mise run test` | Runs the unit and golden tests with the race detector |
| `mise run bench` | Runs the benchmarks of the request path |
| `mise run dev:up` and `mise run e2e` | Starts the local stack and runs the end-to-end tests against it |
| `mise run web:check` | Lints, type checks, tests and builds the web UI |
| `mise run lint:terraform` | Formats, validates, lints and tests `deploy/terraform`, without any account |
| `mise run lint:kubernetes` | Checks the manifests in `deploy/kubernetes` against the Kubernetes schemas |
| `mise run loadtest` | Measures the time the gateway adds, against the local stack |
| `mise run docs:dev` | Serves the documentation website |

The linter is a binary of its own, `./custom-gcl`.
`mise run lint` builds it on first use, which takes a few minutes.

## Know where code goes

`pkg/` holds the building blocks, one package per domain. `internal/app` wires them together, one function per role. `cmd/` exposes that as commands, and `api/` holds the types of the gateway's own API.
Imports go one way, from `cmd/` to `internal/` to `pkg/` to `api/`, and `depguard` fails the lint otherwise.

Three rules are easy to break without noticing:

- The request path never talks to Postgres.
- Every call to a provider goes through the guarded client in `pkg/provider`, because it carries the retention check.
- Prompts, answers and tool arguments never go into errors, logs or spans.

## Keep two versions compatible

During a rollout the old and the new version run at the same time, and a rollback returns to the old one.
A change to the database, the Redis data, the usage events or the sealed content therefore takes two releases: the first reads both formats, the second writes the new one.

## Open a pull request

Titles follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/).
Pull requests are squash-merged, and release-please takes the next version and the changelog from the titles.

- `feat:` adds a feature.
- `fix:` fixes a bug.
- `feat!:` or `fix!:` marks a breaking change. Say in the description what an operator has to do.
- `docs:`, `test:`, `refactor:`, `chore:` and `ci:` don't cause a release.

A first CI job looks at the changed paths and decides which jobs a pull request needs.
"CI passed" sums them up and is the only check the branch protection requires.
The protection is kept as files in `.github/rulesets/` and takes effect when someone imports them in the repository's settings.

## Release

release-please keeps a pull request open with the next version and its changelog.
Merging it creates the tag and the GitHub release.
GoReleaser then builds the archives and the image `ghcr.io/spechtlabs/ai-gateway`, adds an SBOM to each, and signs them with cosign.
To repair a release whose build failed, run the workflow "Release Please & Publish" by hand with its tag.
