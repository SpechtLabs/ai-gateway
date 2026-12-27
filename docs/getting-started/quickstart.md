---
title: Run it on your laptop
icon: mdi:laptop
---

This tutorial starts the whole gateway on your laptop and sends a request through it.
A mock provider answers, so you need no account anywhere and nothing costs money.
That holds for a fresh clone: once a file `deploy/.env` with provider keys exists, the same requests go to those providers and are billed.
At the end you have three gateway replicas behind a load balancer, a signed token, a refused request to compare with an accepted one, and the web UI in your browser.

You need [Docker](https://docs.docker.com/get-started/get-docker/) with Compose, [mise](https://mise.jdx.dev/getting-started.html) and `git`.
The first start builds the image, which takes a few minutes; later starts take seconds.

## Start the stack

```bash
git clone https://github.com/SpechtLabs/ai-gateway.git
cd ai-gateway
mise install
mise run dev:up
```

`mise install` fetches the pinned tools, Go among them.
`mise run dev:up` builds the image, starts the containers and returns once all of them report healthy.
Its last line has to be `MOCK ONLY: no real provider has a key, so no request is billed.`
If it says `REAL PROVIDERS` instead, a provider key is set in `deploy/.env` or in your shell, and the requests of this tutorial are billed.
Every port is bound to `127.0.0.1`, because the mock issuer of this stack signs a token for anyone who asks.

Check that the gateway answers.
A request without a token has to be refused by the gateway itself:

```console
$ curl -s localhost:8080/v1/models
{"error":{"message":"You are not signed in. Send the token from `aigw token` as `Authorization: Bearer <token>`.","type":"invalid_request_error","code":"invalid_api_key","aigw_code":"sign_in_required"}}
```

That 401 is the right answer here.
A connection error means that the stack is not up: `docker compose -f deploy/compose.yaml ps` shows which container is missing.

## Send a request

There are no API keys.
Every request carries a token from an identity provider, and the groups in that token decide what the person may do.
The mock issuer signs one for any name and any groups, valid for an hour:

```bash
TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
```

Send a request in Anthropic's format:

```console
$ curl -si localhost:8080/v1/messages -H "Authorization: Bearer $TOKEN" \
    -d '{"model":"claude-sonnet-5-5","max_tokens":100,"messages":[{"role":"user","content":"Hi"}]}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Aigw-Budget: session; remaining=24.99; limit=25.00; resets=2026-12-27T16:21:42Z
X-Aigw-Budget: weekly; remaining=599.99; limit=600.00; resets=2026-12-27T23:00:00Z
X-Aigw-Request-Id: 01a2b746-3f8b-7163-9e21-6eb5d1eb5370

{"content":[{"text":"This answer comes from the mock provider, not from a model. ...","type":"text"}],"id":"msg_mock_CWZU2WDRZ2YV4UPT","model":"claude-sonnet-5-5","role":"assistant","stop_reason":"end_turn","type":"message","usage":{"input_tokens":100,"output_tokens":40, ...}}
```

Your dates, IDs and remaining amounts differ, and a few headers are left out here.
Three things in this answer come from the gateway and not from the provider:

- `X-Aigw-Request-Id` names the request in the logs, the traces and the web UI.
- Each `X-Aigw-Budget` line is one budget that applies to Eva: $25 per five-hour session and $600 a week, because a rule of the budget policy in `deploy/local/policies` gives the group `engineering` that weekly limit.
- The `model` in the body is the name Eva asked for, whatever the provider calls it.

The same model answers in OpenAI's format, and the gateway translates:

```console
$ curl -s localhost:8080/v1/chat/completions -H "Authorization: Bearer $TOKEN" \
    -d '{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"Hi"}]}'
{"id":"chatcmpl-mock_WQICA4TDTLR7VOE6","object":"chat.completion","model":"claude-sonnet-5-5","choices":[{"index":0,"message":{"role":"assistant","content":"This answer comes from the mock provider, not from a model. ..."},"finish_reason":"stop"}], ...}
```

## See a rule refuse a request

Model access comes from the groups in the token.
In the local configuration `sales` may use Sonnet and Haiku, and only `engineering` may use Fable.
Ask for Fable as someone from sales:

```console
$ SALES=$(curl -s 'localhost:9000/token?user=sam&groups=sales')
$ curl -s localhost:8080/v1/messages -H "Authorization: Bearer $SALES" \
    -d '{"model":"claude-fable-5-2","max_tokens":100,"messages":[{"role":"user","content":"Hi"}]}'
{"type":"error","error":{"type":"permission_error","message":"Your account doesn't have access to \"claude-fable-5-2\". You can use claude-sonnet-5-5, claude-haiku-5-5, haiku.","aigw_code":"model_not_allowed"},"request_id":"01a2b746-3fcd-7a76-b7f6-59be9dc9845d"}
```

The error has the shape of Anthropic's API, because the request did; a client written for that API shows the message as it is.
`aigw_code` is the gateway's own name for the refusal, and [Error codes](../reference/errors.md) lists all of them.
Nothing reached a provider and nothing was charged.

The list of models follows the same rule, so a model picker never offers what a person can't use:

```console
$ curl -s localhost:8080/v1/models -H "Authorization: Bearer $SALES"
{"data":[{"id":"claude-sonnet-5-5","object":"model", ...},{"id":"claude-haiku-5-5","object":"model", ...},{"id":"haiku","object":"model", ...,"alias_of":"claude-haiku-5-5", ...}],"models":[],"object":"list"}
```

`haiku` is a short name that a rule of the local stack answers with `claude-haiku-5-5`.

## Open the web UI

Go to `http://localhost:8080/ui/`.
The mock issuer has no passwords: its form asks for a user and for groups, and believes you.
Enter `eva` with the groups `engineering,admin` to see every page, or leave the groups empty to see what an ordinary user sees: their own budgets, sessions, requests and models.

The requests you just sent as `eva` are under **Sessions**, each with its model, tokens and cost. **Single requests** on that page lists them one by one.
The **Connect** page shows the commands that connect a coding agent to this gateway, with the address filled in.

## Point Claude Code at it

Claude Code reads its address and its token from two environment variables:

```bash
ANTHROPIC_BASE_URL=http://localhost:8080 ANTHROPIC_AUTH_TOKEN=$TOKEN claude
```

The mock gives every prompt the same answer, so this shows that the path works and not much more.
The token lasts an hour, and the last step of this section replaces the two variables with a sign-in that renews itself.

## Stop the stack

The steps after the next one use the running stack, so leave it up if you go on now.
When you are done:

```bash
mise run dev:down
```

This stops the containers and deletes their data, the usage in Postgres included.

## Next

[Write your first configuration](first-configuration.md) builds the smallest configuration that serves one model, so that the files of the stack you just started make sense.
