---
title: Write your first rule
icon: mdi:gavel
---

In this step you give a group a model on the stack that runs on your laptop.
You see the gateway refuse a request, ask it why, write the rule that allows it, test the rule, and send the same request again.

You need the running stack from [Run it on your laptop](quickstart.md) and `aigw` on your `PATH` from [the step before](first-configuration.md#build-aigw).
Work in the clone of the repository.

## See the refusal

Rita is in the group `research`.
Get a token for her from the mock issuer and ask for Fable:

```console
$ RITA=$(curl -s 'localhost:9000/token?user=rita&groups=research')
$ curl -si localhost:8080/v1/messages -H "Authorization: Bearer $RITA" \
    -d '{"model":"claude-fable-5-2","max_tokens":100,"messages":[{"role":"user","content":"Hi"}]}'
HTTP/1.1 403 Forbidden
Content-Type: application/json
X-Aigw-Error: model_not_allowed
X-Aigw-Request-Id: 01a2b746-3fea-7e43-9ed2-cf8d81c41041
X-Should-Retry: false

{"type":"error","error":{"type":"permission_error","message":"Your account doesn't have access to \"claude-fable-5-2\". You can use claude-opus-5-5, claude-sonnet-5-5, claude-haiku-5-5, gpt-6.1-sol, gpt-6-luna, decision-1, haiku.","aigw_code":"model_not_allowed"},"request_id":"01a2b746-3fea-7e43-9ed2-cf8d81c41041"}
```

She may use seven names, and Fable is not among them.

## Ask why

The gateway keeps what it decided about a request, under the ID in `X-Aigw-Request-Id`.
`aigw usage explain` asks for it.
The command talks to the admin role, which the local stack has on port 8082, and here it uses Rita's token, because a person may look at their own requests:

```console
$ export AIGW_ADMIN_URL=http://localhost:8082 AIGW_TOKEN=$RITA
$ aigw usage explain 01a2b746-3fea-7e43-9ed2-cf8d81c41041
Model:    claude-fable-5-2
Refused:  No rule of the policy about access grants the person "claude-fable-5-2". (status 403, model_not_allowed)
```

Use the ID of your own request; this one is from another laptop.

So a rule is missing.
The rules about access are in `deploy/local/policies/access/main.sigil`:

```sigil
policy gateway.access: GatewayAccess@1

when "sales" not in user.groups {
  models(reason: everyone, names: ["*"], except: ["claude-fable-*"])
}

when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, names: ["claude-fable-*"])
}

when "sales" in user.groups {
  models(reason: sales_plan, names: ["claude-sonnet-*", "claude-haiku-*"])
}

// Everybody who can sign in may use the mock MCP servers.
when true {
  servers(reason: everyone, names: ["*"])
}
```

A rule names the models it gives: a name from `deploy/local/aigw.yaml`, or a pattern such as `claude-sonnet-*`.
The first rule gives every model with `*` and leaves the Fable models out with `except`, and the second gives those to the group `engineering` alone.
The last rule is about MCP servers, which this step doesn't need.

You can ask the policy what it gives Rita without sending a request.
`aigw policy eval` takes the input of the policy as JSON and prints every decision with the rule it came from:

```console
$ echo '{"user": {"id": "mock:rita", "groups": ["research"]}}' | aigw policy eval --policy gateway.access deploy/local/policies
gateway.access: 2 decisions
  models(reason: everyone)   deploy/local/policies/access/main.sigil:6:3 (gateway.access)
    names = ["*"]
    except = ["claude-fable-*"]
  servers(reason: everyone)  deploy/local/policies/access/main.sigil:19:3 (gateway.access)
    names = ["*"]
    except = []

trace: 2 candidates
  * models(reason: everyone)   deploy/local/policies/access/main.sigil:6:3 (gateway.access)
      when "sales" not in user.groups
      names = ["*"]
      except = ["claude-fable-*"]
  * servers(reason: everyone)  deploy/local/policies/access/main.sigil:19:3 (gateway.access)
      when true
      names = ["*"]
      except = []
```

One rule about models applies to her, the first, and it leaves Fable out.

## Write the rule

Add this at the end of `deploy/local/policies/access/main.sigil`, with the mistake in it:

```sigil
when "research" in user.groups {
  models(reason: research_evaluates_it, name: ["claude-fable-*"])
}
```

A rule has a condition and a decision.
The reason is a name you choose, and it shows up wherever the decision does, so pick one that says why the rule exists.

Check the policies:

```console
$ aigw policy check deploy/local/policies
deploy/local/policies/access/main.sigil:23:3 (gateway.access): error: decision models needs field "names"
   |
23 |   models(reason: research_evaluates_it, name: ["claude-fable-*"])
   |   ^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
   = help: models takes reason: any, names: list<string>, and except: list<string> = []

deploy/local/policies/access/main.sigil:23:41 (gateway.access): error: decision models has no payload field "name"
   |
23 |   models(reason: research_evaluates_it, name: ["claude-fable-*"])
   |                                         ^^^^
   = help: did you mean "names"? models takes reason: any, names: list<string>, and except: list<string> = []

✗ checked 7 files, 2 errors
Error: check found 2 errors
  - each diagnostic above says where the problem is and how to fix it
```

The field is `names`.
A misspelled field is an error with a line number here, where in a list of YAML rules it would be a rule that never matches.
Correct it and check again:

```console
$ aigw policy check deploy/local/policies
✓ checked 7 files, no problems found
```

## Test it

A rule that compiles can still be the wrong rule.
A file named `*_test.yaml` next to a policy holds cases: an input, and what the policy has to return for it.
Save this as `deploy/local/policies/access/main_test.yaml`:

```yaml
roots: GatewayAccess
cases:
  - name: research gets every model, Fable included
    input:
      user: { id: "mock:rita", groups: [research] }
    expect:
      outcome_in_order:
        - decision: models
          reason: everyone
          payload: { names: ["*"], except: ["claude-fable-*"] }
        - decision: models
          reason: research_evaluates_it
          payload: { names: ["claude-fable-*"] }
        - decision: servers
          reason: everyone
          payload: { names: ["*"] }
  - name: sales still gets Sonnet and Haiku only
    input:
      user: { id: "mock:sam", groups: [sales] }
    expect:
      outcome_in_order:
        - decision: models
          reason: sales_plan
          payload: { names: ["claude-sonnet-*", "claude-haiku-*"] }
        - decision: servers
          reason: everyone
          payload: { names: ["*"] }
```

The first case is your rule.
The second pins what must not change: an access policy collects the decisions of every rule that applies, and the case lists all of them, so a rule that gave `sales` more than before would fail it.

```console
$ aigw policy test deploy/local/policies
ok    deploy/local/policies/access/main_test.yaml  2 cases
✓ 2 cases passed in 1 file
```

Ask the policy about Rita once more:

```console
$ echo '{"user": {"id": "mock:rita", "groups": ["research"]}}' | aigw policy eval --policy gateway.access deploy/local/policies
gateway.access: 3 decisions
  models(reason: everyone)               deploy/local/policies/access/main.sigil:6:3 (gateway.access)
    names = ["*"]
    except = ["claude-fable-*"]
  models(reason: research_evaluates_it)  deploy/local/policies/access/main.sigil:23:3 (gateway.access)
    names = ["claude-fable-*"]
    except = []
  servers(reason: everyone)              deploy/local/policies/access/main.sigil:19:3 (gateway.access)
    names = ["*"]
    except = []

trace: 3 candidates
  * models(reason: everyone)               deploy/local/policies/access/main.sigil:6:3 (gateway.access)
      when "sales" not in user.groups
      names = ["*"]
      except = ["claude-fable-*"]
  * models(reason: research_evaluates_it)  deploy/local/policies/access/main.sigil:23:3 (gateway.access)
      when "research" in user.groups
      names = ["claude-fable-*"]
      except = []
  * servers(reason: everyone)              deploy/local/policies/access/main.sigil:19:3 (gateway.access)
      when true
      names = ["*"]
      except = []
```

The first rule still leaves Fable out of its own grant, and the new rule gives it: what one rule leaves out, another can grant.

## Send the request again

The stack reads `deploy/local/policies` from your disk.
A worker looks for a changed tree once a minute, compiles it, and hands it to the replicas, so nothing has to be restarted.
Wait a minute, then repeat the request from the beginning:

```console
$ curl -si localhost:8080/v1/messages -H "Authorization: Bearer $RITA" \
    -d '{"model":"claude-fable-5-2","max_tokens":100,"messages":[{"role":"user","content":"Hi"}]}'
HTTP/1.1 200 OK
Content-Type: application/json
X-Aigw-Request-Id: 01a2b751-9c1e-7d02-8a55-0c3f6e1b7a90
...

{"content":[{"text":"This answer comes from the mock provider, not from a model. ...","type":"text"}],"id":"msg_mock_...","model":"claude-fable-5-2","role":"assistant", ...}
```

If the 403 is still there, the minute isn't over.
Had you saved the rule with its mistake, the answer would have stayed a 403 as well: a tree that doesn't compile is never handed out, and the replicas keep the last one that did.

Ask for the decision about this request, with the ID from its `X-Aigw-Request-Id` header.
The first lines name your rule and the reason you gave it:

```console
$ aigw usage explain <request ID>
Model:    claude-fable-5-2
Allowed:  The rule at access/main.sigil:23 (research_evaluates_it) grants "claude-fable-*", which covers the model.
Routed:   The rule at models/main.sigil:10 (must_not_be_stored) says where the model runs, and in which order.
...
```

## Next

You changed the files of the stack.
`git checkout deploy/local/policies` and deleting `main_test.yaml` put them back, or leave them as they are: the next step doesn't depend on it.

[Connect a coding agent](connect-a-coding-agent.md) signs you in at this gateway and points Claude Code at it.
