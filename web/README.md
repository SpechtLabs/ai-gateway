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
- `src/components/ui` holds shadcn components on Base UI, restyled and kept as our own source.
- `src/lib` holds code without any markup: formatting, the filter language, the API client.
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

### Rules for changes

- **No inline styles in the exported HTML.** The Content-Security-Policy allows none, and the build fails if it finds one. A `style` attribute that React sets after loading is fine.
- **No files from other hosts**, such as fonts. The policy blocks them.
- **Gray and ink for the interface, color for data.** A color means a model line, or a state that needs attention. A state always has an icon or a word as well.
- **Colors belong to a model line**, not to a rank. `src/lib/model-lines.ts` assigns them. Their order was checked for color blindness.

## How it is served

`web.NewHandler()` returns an `http.Handler`. Mount it at `/`, below the more specific `/api/`, `/auth/` and inference routes.

- `/sessions/view` is served from `sessions/view.html`. Details are addressed with a query parameter, because a static export has no dynamic routes.
- Files below `/_next/static/` have their content's hash in the name and are cached for a year. Everything else is checked with an `ETag` every time.
- Inline scripts are allowed by their hash, which the handler computes at startup.
- `out/.gitkeep` is in Git, so the Go package compiles without the UI. Such a binary answers with a page that says how to build it. `Built()` reports it.

## The API it expects

The types are in `api/v1alpha1`. These points go beyond them:

- **Errors** are `{"message": "...", "advice": ["..."]}` with a fitting status. On 401 the UI goes to `/auth/login?return=<path>`. Accept only a path on this host as `return`.
- **Changes** carry the header `X-Aigw-Csrf: 1`. `POST /auth/logout` carries it too, and the UI then shows its own `/signed-out` page.
- **Lists** should be `[]` when empty. The UI also accepts `null`.
- **`scope=me`** limits `usage/summary`, `usage/events` and `sessions` to the caller. Without it, viewers and admins see everyone. Users always see only themselves, also when they ask for more.
- **`from` is included, `to` is not.** They apply to the start of a request, and for `sessions` to the start of the session. They add to `after:` and `before:` in `q`.
- **Days** in the summary are UTC days, as `2026-12-01`.
- **Rows grouped by user** may have an extra `userName` in `key`. Without it the UI shows the ID.
- **`users?q=`** is plain text, not the filter language. It matches a part of the name or the ID.
- **`GET /api/v1/users/{id}`** returns one `User`, or 404.
- **`usage/events?order=desc`** starts with the newest. `nextCursor` is the cursor of the last item, and the next page holds smaller ones. The UI asks for 100 and stops at a shorter page.
- **`POST /api/v1/shadow/runs`** takes `tag`, `samplePercent` and `durationSeconds`. `mode` is optional and can only be `replay`. The tag `policies` also needs `policies`, a zip file as base64, which only the CLI sends.
- **`nextPage`** is opaque. The UI sends it back as `page`, with the other parameters unchanged.

## The filter language

Search, Sessions and Usage send it as `q`. The UI checks and completes it, and the server interprets it.
An invalid query must be answered with 400, never with unfiltered results.

```text
model:opus cost:>1 client:codex status:error user:eva after:2026-12-01
```

### Syntax

```text
query    = [ term { space term } ]
term     = filter | text
filter   = name ":" value { "," value }
value    = one or more characters or quoted parts
quoted   = '"' { character | '\"' | '\\' } '"'
```

- Terms are separated by white space. All of them have to match, also when a name appears twice: `cost:>1 cost:<5`.
- A comma means or: `model:opus,sonnet`. Only `model`, `upstream`, `client`, `user`, `group`, `session` and `status` accept several values.
- Inside double quotes, spaces, commas and colons are ordinary characters, `\"` is a quote and `\\` a backslash. Any other backslash is an ordinary character, inside and outside quotes.
- The first colon outside quotes ends the name. Names ignore case. An unknown name is an error, not text.
- A term without such a colon is text. Commas in it are ordinary characters.
- An empty value, empty quotes and a missing closing quote are errors.

### Filters

| Filter     | Values                       | Matches                                              |
| ---------- | ---------------------------- | ---------------------------------------------------- |
| text       |                              | Part of the request ID or the session ID             |
| `model`    | text                         | Part of `model` or `requestedModel`                  |
| `upstream` | text                         | Part of the upstream's name                          |
| `client`   | text                         | Part of the client's name                            |
| `user`     | text                         | Part of the user's ID or name                        |
| `group`    | text                         | The whole name of one of the caller's groups         |
| `session`  | text                         | Part of the session ID                               |
| `status`   | `error`, `ok`, or 100 to 599 | Status 400 and up, below 400, or exactly this status |
| `cost`     | comparison with dollars      | `costMicros`                                         |
| `duration` | comparison with a duration   | `durationMillis`                                     |
| `after`    | date or time                 | Started at this time or later                        |
| `before`   | date or time                 | Started earlier than this time                       |

- Text ignores case. `%` and `_` are ordinary characters, so escape them for `LIKE`.
- A comparison starts with `>`, `<`, `>=` or `<=`, which can't be left out.
- Dollars have up to nine digits before and six after the point, with an optional `$` in front: `cost:<=$0.25`. Convert them to micros without floating point.
- A duration is one or more numbers, each with the unit `ms`, `s`, `m` or `h`, which add up: `duration:>=1h30m`. Numbers have up to nine digits before and three after the point. `ms` takes whole numbers.
- A date is `2026-12-01` and means 00:00 UTC. So `after:2026-12-01` includes that day, and `before:2026-12-01` ends with the day before. A time is RFC 3339 with a zone and up to three decimals: `2026-12-01T09:30:00+01:00`. Days that don't exist are errors.

### Sessions

For `GET /api/v1/sessions` the filters fall into two kinds:

- `user`, `session`, `cost`, `duration`, `after` and `before` look at the session: its total cost, the time from its first request to the end of its last, and its start. Text matches the session ID or the ID of any of its requests.
- `model`, `upstream`, `client`, `group` and `status` look at requests. At least one request must match all of them together. So `model:haiku status:error` finds sessions where a Haiku request failed.

Totals in the answer always cover the whole session, not only the matching requests.

### Test cases

`testdata/query-cases.json` holds queries with the expected result, and example events with what each query matches.
The tests of the UI use it, and the server's parser should run the same file. `errorAt` is where the faulty term starts and ends.
`src/lib/query/grammar.ts` and `src/lib/query/evaluate.ts` are the reference.
