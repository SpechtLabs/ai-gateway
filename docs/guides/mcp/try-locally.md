---
title: Try the MCP gateway locally
icon: mdi:laptop
---

Use this guide to see the MCP gateway work on your laptop before you configure a real server.
The local stack has fake servers for every way the gateway can sign in.

## Before you start

- The local stack running, as in [Run it on your laptop](../../getting-started/quickstart.md).
- `curl`, and `bin/aigw` from the repository for the commands.

## Know the servers

The configuration is `deploy/local/aigw.yaml`.
Every server is a part of the mock and has the tools `echo`, `whoami` and `slow`.
`modern` and `legacy` also have `ask` and `link`, with which a server asks the person something in the middle of a call.
The access policy of the stack, `deploy/local/policies/access/main.sigil`, grants every server to everyone who can sign in.

| Server | Address | Shows |
|---|---|---|
| `modern` | `/mcp/modern` | A server of the new generation, without sessions. Its tools are pinned |
| `legacy` | `/mcp/legacy` | A server of the old generation, with sessions, `tools: open` and a limit of 30 calls a minute |
| `older` | `/mcp/older` | The transport before Streamable HTTP, `transport: sse` |
| `personal` | `/mcp/personal` | `auth: user`: every person signs in on a consent page of the mock |
| `signed` | `/mcp/signed` | `auth: signed`: lets a request in only if its token verifies against the gateway's public keys |
| `exchanged` | `/mcp/exchanged` | `auth: exchange`: lets a request in only with a token the mock gave in exchange for yours |

## Call a tool

1. Get a token from the mock issuer:

   ```bash
   TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
   ```

2. Call `echo` at `legacy`, which has `tools: open` and works at once:

   ```console
   $ curl localhost:8080/mcp/legacy -H "Authorization: Bearer $TOKEN" \
       -H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: tools/call' -H 'Mcp-Name: echo' \
       -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hello"},
            "_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}'
   {"jsonrpc":"2.0","id":1,"result":{"content":[{"text":"hello","type":"text"}],"isError":false}}
   ```

   That is a request of the new generation to a server of the old one.

## Approve the pinned tools

The tools of `modern` and `personal` wait for an approval.

1. Sign in as an admin for the commands:

   ```bash
   export AIGW_ADMIN_URL=http://localhost:8082
   export AIGW_TOKEN=$(curl -s 'localhost:9000/token?user=root&groups=admin')
   ```

2. Look at what waits and approve it:

   ```bash
   bin/aigw mcp review modern --check
   bin/aigw mcp approve modern --all
   ```

**Tools** in the web UI at `http://localhost:8080/ui/` does the same.

## Connect your own account

Open **Tools** in the web UI and connect `personal`.
The mock shows a consent page in place of a real authorization server.

## See who a server is told calls

`signed` and `exchanged` are told who calls without anybody signing in there.

Call `whoami` at `/mcp/signed` to see the token the gateway signed for you:

```bash
curl -s localhost:8080/mcp/signed -H "Authorization: Bearer $TOKEN" \
  -H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: tools/call' -H 'Mcp-Name: whoami' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"whoami","arguments":{},
       "_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}'
```

The text of the result is `Bearer` and a JWT.
Its payload names the gateway as `iss`, you as `sub`, and `mock-signed` as `aud`, the audience the configuration sets for this server.
The same call at `/mcp/exchanged` returns the token the mock gave in exchange for yours.

## Check that it worked

List the calls.
With the token of an admin you see everybody's:

```console
$ bin/aigw mcp calls --limit 3
AT                   USER             SERVER  TOOL  DECISION  TOOK  WHY
2026-12-27 11:33:10  eva@example.com  legacy  echo  flagged   3ms   The rule at tool/main.sigil:6 noted it, with the reason "destructive".
```

The call is flagged because the tool policy of the stack, `deploy/local/policies/tool/main.sigil`, flags every call of a tool that is marked as destructive, and a tool of a server with `tools: open` counts as one.
The Tools page of the web UI lists the same under **Calls**.

## Related

- [Work on the local stack](../develop/local-stack.md) describes the rest of the stack.
- [Add an MCP server](add-a-server.md) continues with a real server.
- [Use MCP servers through the gateway](../use/mcp.md) shows how a coding agent connects.
