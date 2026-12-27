---
title: How budgets are counted
icon: mdi:cash-clock
---

A budget is a limit in US dollars, a window of time and a set of models, counted per person.
This page explains which budgets a request meets, whose limit applies, what a request costs, and what happens to the count when something breaks.
[Give groups models and budgets](../guides/configure/groups-and-budgets.md) and [Give a group a higher budget](../guides/policies/budgets.md) are the guides for setting one up.

## Which budgets a request meets

Every budget whose models include the request's model counts it, and every one of them has to have room.
With the budgets of the example configuration, a request for Fable counts against three at once:

```mermaid
flowchart LR
  Q[Request for claude-fable-5-2] --> S[session: 5 hours, all models]
  Q --> W[weekly: all models]
  Q --> F[fable-weekly: only Fable]
  S & W & F --> D{all have room?}
  D -- yes --> G[goes ahead]
  D -- no --> X[429, names the budget]
```

A budget without `models` counts every model.
A request that names a second model, such as an advisor, also meets that model's budgets.

There are two kinds of window.
A `fixed` window follows the calendar: every hour, day, week or month, in the timezone you give it.
A `session` window opens with the person's first request and closes after its `duration`; the next request after that opens a new one.
The name is historical: it is a window per person, and not one per conversation.

## Whose limit applies

For each budget, the gateway takes the first of these that exists:

1. The person's own limit from the limits file, whether it is higher or lower than what a rule gives.
1. The highest limit among the rules of the [budget policy](../reference/policies/gateway-budget.md) that apply to the person, where `unlimited` is higher than every amount.
1. `default`.

A budget without a `default` applies only to the people a rule or the limits file names.
`unlimited` switches a budget off for someone, and `0` closes the models it covers.

The windows and defaults are inventory and the limits are rules, for the reasons in [Rules and inventory](policies.md).
That gives you the unusual cases without new concepts.
To put one person on a monthly window, set them to `unlimited` in the weekly budget and give them a limit in a monthly budget that has no default.
The example policy does this for pipelines:

```sigil
when "ci" in user.groups {
  unlimited(reason: pipelines_have_a_monthly_budget, budget: "session")
  unlimited(reason: pipelines_have_a_monthly_budget, budget: "weekly")
}

when user.id == "github-actions:example-org/code-review" {
  limit(reason: review_pipeline, budget: "pipelines", dollars: 2000)
}
```

A rule can name a person by `user.name` or by `user.id`, the ID from `userClaim`.
Spend is stored under the ID, so a changed name doesn't reset it; a rule written with the old name stops matching, though, so use IDs for limits that matter.

Temporary grants are the one budget action outside the configuration and the policies.
An admin adds dollars to one person's budget until the current window ends, with a reason, and the audit log keeps who did it.

## What a request costs

Providers report tokens and the gateway multiplies.
Each kind of token has its own rate, in dollars per million:

| Tokens | Rate |
|---|---|
| New input | `input` |
| Output, reasoning included | `output` |
| Input read from the provider's cache | `cacheRead`, or `input` where the provider has no price for it |
| Input written to the five-minute cache | `cacheWrite` |
| Input written to the one-hour cache | `cacheWrite1h` |

A price can have tiers: above a number of input tokens, every rate of the request is the tier's.
A [web search that the gateway runs](web-search.md) costs `webSearch.pricePerThousand` divided by a thousand.
`discount` of an upstream lowers the rates that were looked up at the provider; a rate you wrote into the configuration yourself counts as negotiated already and stays as it is.

Money is a whole number of millionths of a dollar from the first multiplication on, and each request is rounded up to the next millionth.
No float adds up differently on two replicas.

The price belongs to the upstream that served the request, because the same model can cost differently at two providers.
A request that failed over is charged at the price of the upstream that answered.
When Claude answers with another model than the one you asked for, through `fallbacks` or the advisor tool, each attempt costs what its own model costs.
The gateway adds them up, declined attempts included.
A model the provider names and nobody configured costs what the dearest model of the request would.
A model without any price is refused, since it would pass every budget for free; `price: free` is the only way to say that a model costs nothing per token.

## When the money is counted

The check happens before the provider is called, and the cost is added after the last byte.
Between the two, nothing is reserved.

```mermaid
sequenceDiagram
  participant S as serve
  participant R as Redis
  S->>R: start: is anything spent under every limit?
  R-->>S: yes, slot taken
  Note over S: the provider answers, for seconds or minutes
  S->>R: settle: add the cost, free the slot, append the event
```

So a person can overspend by what they have in flight when the limit is reached.
`server.maxConcurrentPerUser` bounds that: with the default of 20, the overshoot is at most 20 requests.
The alternative, reserving an estimate up front, refuses people whose requests would have fitted, and the estimate for an agent that may write 64,000 tokens of output is large.

A request is charged to the windows it started in, also when it ends after midnight on Sunday.

Both steps are one script each in Redis, the start and the settle of [the request path](request-path.md#the-steps), so two replicas can't both take a person's last slot.
The settle script remembers what it charged for each request ID, so running it twice adds only the difference.
[What Redis keeps for a request](#what-redis-keeps-for-a-request) says for how long, and what that costs.

## When the count has to be guessed

| Situation | What is charged | Marked as |
|---|---|---|
| The provider reported the usage | Exactly that | `final` |
| The client disconnected | The gateway keeps reading the provider's answer for up to 30 seconds to learn the real numbers. If they don't arrive, it charges the input, what was streamed, and 1,000 tokens for reasoning that never showed | `partial` |
| The stream broke off at the provider | The same | `partial` |
| The replica died with the request open | A worker settles it after about 10 seconds from the size of the request body. If the replica was only cut off and reports the real cost later, the charge is corrected | `estimated` |

The usage events carry this mark, so a report can show how much of a total is measured.

## What Redis keeps for a request

While a request runs, its record sits in a hash of its replica, and the settle script deletes it.
After the request the script leaves one key, `aigw:settled:<request ID>`, which is how it recognizes a second settle of the same request.
There are three ways one can arrive:

| The second settle | When it arrives | What the key has to hold |
|---|---|---|
| The replica's settle ran, but the answer got lost, so the replica sends it again | As soon as the replica reaches Redis, which is seconds, or minutes if Redis was away | The cost, to see that nothing is left to add |
| A worker took the replica for dead and sends an estimate, while the replica settled first | Within seconds: the worker read the open requests just before | Nothing but its existence. An estimate never replaces a measured cost |
| A worker's estimate came first, and the replica was only cut off and reports the real cost | When the request ends, which can be an hour later | The estimate and the windows it was charged to, so that the difference goes to the same windows |

The first two follow a measured cost, and so the key is then the cost as a number and lives for an hour.
A replica serves without Redis for 5 minutes, so an hour covers a partition twelve times as long as one it works through.
Only the third needs more: after an estimate the key also holds the charged windows and lives for a day, which is longer than any request.
Such a key exists only for requests that were open on a replica when it died.

The key is the one thing the gateway writes for every request and keeps afterwards, so its size decides how much memory Redis needs at a steady load.
Measured on Valkey 8.1, the keys with 90,000 of them and the event with 50,000:

| | Per request | Lives for | At 100 requests per second |
|---|---|---|---|
| The key after a measured cost | 107 bytes | 1 hour | 360,000 keys, 39 MB |
| For comparison, the key as a hash with the windows, kept for a day | 403 bytes | 24 hours | 8.6 million keys, 3.5 GB |
| The record of a running request | About the size of its event | As long as the request runs | A few MB, with a few thousand requests open |
| The usage event until a worker wrote it to Postgres | About 1 KB | Seconds. As long as Postgres is down otherwise | Under 1 MB. 373 MB for each hour without Postgres, 9 GB after 24 hours |

The event in that measurement took 1,036 bytes. It had a name, three groups, a program with its version, a session, two tags and two budgets; an event with findings or with several attempts is larger.
Waiting events are therefore the only thing that fills Redis, and [the operations guide](../guides/operate/respond.md#handle-an-outage) says how long a node lasts.

What the hour gives up: a replica that was cut off from Redis for more than an hour, and that holds a settle whose answer it never got, charges that request twice when it returns.
Both have to happen to the same request, and the charge then counts twice in that person's budget windows. The usage report still shows the request once, because Postgres stores a request under its ID.

## When Redis is away

Budgets live in Redis, and Redis can fail.
The gateway keeps answering for five minutes and then stops, because unlimited spending is worse than an outage.

During those five minutes:

- A replica uses the last spend it saw for a person and counts on top of it in its own memory. Someone it has never seen gets an allowance of $5.
- Blocked users stay blocked, because the list is in every replica's snapshot. A replica that starts while Redis is empty has no list, so it isn't ready until a worker has filled Redis.
- Finished requests are kept in memory and written to the log, without content. They are settled when Redis returns. A replica that is told to stop keeps trying for 5 seconds, which is enough for a worker that is about to fill an empty Redis. If the replica stops or dies before that, `aigw usage import` reads them from the log. Importing a log twice changes nothing, and that holds for a week after the requests ended. Older ones are left out.

`aigw_requests_degraded_total` counts the requests decided this way.

A Redis that comes back empty must not hand everyone a fresh budget.
A marker key says that the state is complete; while it is missing, replicas behave as if Redis were still away, with the same five minutes, and a worker restores this window's spend, the grants and the blocks from Postgres before it sets the marker.
If Redis kept usage events that no worker has stored yet, because it lost the marker and little else, the restore adds what they charged to the numbers of Postgres, each event once, so the budget doesn't forget them.
Don't create the missing keys by hand.

## What a person sees

Every answer carries one header per budget:

```text
X-Aigw-Budget: weekly; remaining=12.40; limit=150.00; resets=2026-12-21T23:00:00Z
```

A refused request names the budget, the amounts and the time it starts over, in the error format of the client's own API, so a coding agent shows it as it is.
`GET /api/v1/budgets/me` and the first page of the web UI show the same numbers.

## The total of everyone

Limits per person don't bound the sum.
A default of $150 a week for 1,000 people allows about $650,000 a month, which is why `spendAlerts` watch the total and raise `aigw_spend_alert` at a warning and an alert level.
They refuse nobody.
