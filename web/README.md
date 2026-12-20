# Web UI

The gateway's web UI shows usage, sessions and budgets to everyone, and administration to viewers and admins.
It is a Next.js app that is exported as static files and embedded into the `aigw` binary, so production needs no Node server.

## Work on it

| Task                   | What it does                                                             |
| ---------------------- | ------------------------------------------------------------------------ |
| `mise run web:install` | Installs the packages from the lockfile                                  |
| `mise run web:dev`     | Starts the UI on `http://127.0.0.1:4100`, with a mock API on port 4101   |
| `mise run web:check`   | Lints, checks the types and runs the tests                               |
| `mise run web:types`   | Writes `src/lib/api/types.gen.ts` again after a change in `api/v1alpha1` |
| `mise run web:build`   | Exports the UI into `out/`, which the next Go build embeds               |

The layout:

- `src/app` holds one small file per address, `src/views` the pages behind them, `src/components` the parts they share.
- `src/components/ui` holds the small parts, such as buttons and tables, on [Base UI](https://base-ui.com). They are our own source: change them in place.
- `src/lib` holds code without any markup: formatting, the filter helpers, the API client.
- `mock` implements the API below with invented data.
- `embed.go`, `handler.go` and `asset.go` serve the export.

### Other states of the mock

Set a cookie in the browser's console, for example `document.cookie = "mock_role=viewer"`, and reload.

| Cookie                                | Effect                                     |
| ------------------------------------- | ------------------------------------------ |
| `mock_role=user`, `viewer` or `admin` | Your role. The default is `admin`          |
| `mock_empty=1`                        | No data                                    |
| `mock_fail=/api/v1/sessions`          | Paths that start like this answer with 503 |
| `mock_delay=2000`                     | Every answer takes this many milliseconds  |
| `mock_without=/api/v1/health`         | Paths that start like this answer with 404 |

### How it looks, and why

The UI borrows from public signs: a black band on top that says where you are, heavy rules that start a section, large plain words, and color only where it carries meaning.

- **A page answers first.** Its heading or first sentence says the thing people came for, such as "Your weekly budget is used up". Numbers stand inside sentences, not in rows of tiles.
- **No cards.** A section starts with a 2px rule and a heading. Rows are divided by hairlines. Boxes with a tint are for notices only.
- **Ink for the interface, color for data.** A color means a model line, or a state that needs attention. A state always has an icon or a word as well.
- **Colors belong to a model line**, not to a rank. `src/lib/model-lines.ts` assigns them. Their order was checked for color blindness.
- **Yellow means "you are here".** It marks the current page in the band and the keyboard focus, and nothing else.
- **One typeface.** Overpass sets everything. Overpass Mono is for text people copy: commands, IDs and addresses. Both are under the SIL Open Font License and come from the `@fontsource-variable` packages, so the build bundles them.
- **Plain words.** Provider, not upstream. Person, not user. Reused input, not cache hits. An error says what happened and what to do. An empty list says what would fill it.

### Rules for changes

- **No inline styles in the exported HTML.** The Content-Security-Policy allows none, and the build fails if it finds one. A `style` attribute that React sets after loading is fine.
- **No files from other hosts**, such as fonts. The policy blocks them.
- **Look at it.** With `mise run web:dev` running, `bun scripts/shots.ts <directory>` saves every page in light and dark at desktop and phone width. A second argument limits it to names that contain it, such as `models-phone`. It needs `pnpm exec playwright install chromium` once.

### Charts

The charts are drawn by hand in SVG. The numbers behind each one are computed in `src/lib` without any markup, so they have tests.

- **Where the money went** (`src/lib/flow.ts`, `src/components/flow.tsx`) is a Sankey diagram. No band is thinner than three pixels, and a band that is drawn thicker than it is has dashes and is counted below the chart. The square-root and logarithmic heights say "Not to scale" themselves. Names are ordered so that bands cross as little as possible, and the arrow keys follow the money from a name to a band to the next name.
- **Who spent it, and on what** (`src/lib/sunburst.ts`, `src/components/sunburst.tsx`) is a sunburst. Its rings have the same area, so a slice is as large as its share in every ring. Slices too narrow to point at fold into one striped slice that opens. The list beside it is the legend and carries the numbers.
- **What failed, and on whose side** (`src/lib/health.ts`, `src/components/health.tsx`) is a timetable with a row for each provider. A time without requests is a dash, never a healthy bar.

Every chart has the same numbers as a table or a list, and every mark leads to the requests behind it.

### Where the Providers page gets its numbers

`GET /api/v1/health` answers what failed and on whose side, and the filter names `side`, `error_code` and `tried` lead from a mark to the requests behind it. The mock serves the same from `mock/health.ts`. Against a gateway from before the endpoint existed, which answers 404, the page shows the provider list without the timetable.

The gateway keeps no usage event for a request it refuses before it starts, such as one against a used-up budget. It counts them, and the report carries the counts as `refusals` (by code) and as `refused` in the buckets without a provider. The page shows them as numbers without a link, and the mock invents such counts in `stageRefusals` instead of writing events. A gateway that doesn't send `refusals` gets a page without the "Refused" row.

The rings of the Spending page ask for `groupBy=user,model&top=25`. The row with the empty user is everyone else: it is striped, labelled from `others`, and can't be opened.

### Colors of marks

Every text color reaches 4.5:1 on its background and every mark 3:1, in light and dark. Separators, disabled controls and marks that are dimmed while another one is pointed at are the exceptions. Measure again after changing a color in `globals.css`.

### The opened request

A request opens to its facts, then to "Why it went here" and, where the gateway keeps content, "What it carried". The gateway doesn't serve either yet. `src/lib/api/pending.ts` holds the shapes this UI proposes for them, and `mock/decision.ts` invents the data. When the gateway's own types arrive, replace the ones in `pending.ts` by imports from `types.gen.ts`.

- `GET /api/v1/usage/events/{id}/decision` is asked for when the row opens. A request that went to the first provider, was answered on the first try and was changed by nothing gets one sentence, with every step folded below it. Anything else is told step by step. Each reason is a sentence with a code: the page shows the sentence, and a button copies the code. A 404 leaves the section out.
- `GET /api/v1/usage/events/{id}/content` is asked for only when the person presses the button, because the gateway writes every reading into its audit log. An event says with `content` whether there is something to read: `readable`, `restricted` (one line says so) or nothing (no section).
- `contentStorage` on `/api/v1/me` puts one line under the navigation of every page, for everyone, while the gateway keeps prompts and answers.
- `/search?q=...&open=first` opens the first row. The Providers page uses it to show one request of a failover.

The mock cookies `mock_content=off` (nothing is kept) and `mock_role=viewer` (kept, not readable) show the other states.
The cookie `mock_account=deactivated` or `mock_account=not_provisioned` makes every route answer 403 with that code, which shows the page for an account that may not use the gateway.

## How it is served

`web.NewHandler()` returns an `http.Handler`. The export is built with the base path `/ui`, so mount the handler at `/ui/` and strip that prefix, as `pkg/adminapi` does. The API stays at `/api/` and the sign-in at `/auth/`, which lets one address serve the UI next to the inference API under `/v1/`.

- `/sessions/view` is served from `sessions/view.html`. Details are addressed with a query parameter, because a static export has no dynamic routes.
- Files below `/_next/static/` have their content's hash in the name and are cached for a year. Everything else is checked with an `ETag` every time.
- Inline scripts are allowed by their hash, which the handler computes at startup.
- `out/.gitkeep` is in Git, so the Go package compiles without the UI. Such a binary answers with a page that says how to build it. `Built()` reports it.

## The API it expects

The types are in `api/v1alpha1`. These points go beyond them:

- **`GET /api/v1/models?all=true`** feeds the Models pages and the command palette. Entries with `allowed: false` are shown with the groups in `grantedTo`. `route` is in the order the gateway tries, and `skippedUntil` in the future marks a provider that is passed over.
- **`GET /api/v1/connect`** gives the Connect page the address to put into commands. Without `gateway` the UI uses the address it was loaded from.
- **`usage/summary?groupBy=hour,upstream`** feeds the traffic of each upstream. `hour` is the start of the hour in UTC, as `2026-12-01T13:00:00Z`. `durationMillis` and `firstByteMillis` are sums, and the UI divides them by `requests`.
- **Errors** are `{"message": "...", "advice": ["..."]}` with a fitting status. On 401 the UI goes to `/auth/login?return=<path>`. Accept only a path on this host as `return`.
- **Changes** carry the header `X-Aigw-Csrf: 1`. `POST /auth/logout` carries it too, and the UI then shows its own `/signed-out` page.
- **Lists** should be `[]` when empty. The UI also accepts `null`.
- **`scope=me`** limits `usage/summary`, `usage/events` and `sessions` to the caller. Without it, viewers and admins see everyone. Users always see only themselves, also when they ask for more.
- **`from` is included, `to` is not.** They apply to the start of a request, and for `sessions` to the start of the session. They add to conditions on `started` in `q`.
- **Days** in the summary are UTC days, as `2026-12-01`.
- **Rows grouped by user** may have an extra `userName` in `key`. Without it the UI shows the ID.
- **`users?q=`** is plain text, not the filter language. It matches a part of the name or the ID.
- **`GET /api/v1/users/{id}`** returns one `User`, or 404.
- **`usage/events?order=desc`** starts with the newest. `nextCursor` is the cursor of the last item, and the next page holds smaller ones. The UI asks for 100 and stops at a shorter page.
- **`POST /api/v1/shadow/runs`** takes `tag`, `samplePercent` and `durationSeconds`. `mode` is optional and can only be `replay`. The tag `policies` also needs `policies`, a zip file as base64, which only the CLI sends.
- **`nextPage`** is opaque. The UI sends it back as `page`, with the other parameters unchanged.

## The filter language

Requests, Sessions and Usage send a filter as `q`.
The language is [filt-rs](https://github.com/SierraSoftworks/filters), which the server parses with [filtrs-go](https://github.com/SpechtLabs/filtrs-go) and turns into SQL in `pkg/store/filter`.
The server is the only judge of a filter: it answers an invalid one with 400 and a message, which the filter bar shows.

```text
model contains "opus" && cost > 1 && !error
"engineering" in groups && started > ago(1d)
session.cost > 5 && client in ["codex", "claude-code"]
```

### What the UI does

- `GET /api/v1/filter/properties` lists the names a filter can use, with their type, a description and an example. The completion and the help dialog show that list, so a new property on the server needs no change here.
- `src/lib/filter/language.ts` splits a filter into words and builds the filters behind links, such as a model's row on the overview.
- `src/lib/filter/complete.ts` suggests properties, the operators that fit a property's type, and known values.

### Rules worth knowing

- Text compares without regard to case. Operators ending in `_cs` compare exactly.
- Text needs double quotes. Durations carry a unit: `500ms`, `30s`, `5m`, `2h`, `7d`.
- `matches` isn't available, because the filter runs in Postgres. Use `like` with `*` and `?`.
- The names with `session.` are totals of a conversation and only work for `GET /api/v1/sessions`.
- For sessions, a filter that names something of a single request matches when one request of the session satisfies all of it. Totals in the answer always cover the whole session.

### Test cases

`pkg/store/postgres/testdata/search-cases.json` holds example events and filters with what each one finds.
The server runs them against Postgres, and `tests/filter.test.ts` runs them against the mock API in `mock/filter.ts`, so the two can't drift apart.
