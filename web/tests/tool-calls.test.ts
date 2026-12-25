import { describe, expect, it } from "vitest";
import { createMock } from "../mock/api.ts";
import type { ToolCallList } from "../src/lib/api/types.gen.ts";
import {
  bytes,
  callsHref,
  callsLead,
  callsPath,
  clientName,
  decisionOf,
  sessionCallsHref,
  tally,
} from "../src/lib/tool-calls.ts";

const calls = (...decisions: string[]) => decisions.map((decision) => ({ decision }));
const plain = { more: false, everyone: false, days: 7, filtered: false };

describe("what the gateway decided", () => {
  it("takes a decision it doesn't know for a call that went through", () => {
    expect(decisionOf({ decision: "quarantined" })).toBe("allowed");
    expect(decisionOf({ decision: "denied" })).toBe("denied");
  });

  it("counts each kind", () => {
    expect(tally(calls("allowed", "denied", "denied", "redacted", "flagged", "new"))).toEqual({
      calls: 6,
      denied: 2,
      redacted: 1,
      flagged: 1,
    });
  });
});

describe("the sentence above the list", () => {
  it("says that everything went through", () => {
    expect(callsLead(calls("allowed", "allowed"), plain)).toBe(
      "In the last 7 days your agent made 2 tool calls. The gateway let all of them through.",
    );
    expect(callsLead(calls("allowed"), { ...plain, days: 1 })).toBe(
      "Today your agent made 1 tool call. The gateway let it through.",
    );
  });

  it("names what the gateway did, each kind once", () => {
    expect(callsLead(calls("allowed", "denied", "redacted", "flagged", "allowed"), { ...plain, everyone: true })).toBe(
      "In the last 7 days people's agents made 5 tool calls. The gateway refused 1, took a secret out of 1 and noted 1 for a rule.",
    );
    expect(callsLead(calls("denied", "denied"), plain)).toBe(
      "In the last 7 days your agent made 2 tool calls. The gateway refused all of them.",
    );
    expect(callsLead(calls("denied"), plain)).toBe(
      "In the last 7 days your agent made 1 tool call. The gateway refused it.",
    );
  });

  it("claims no total while pages are left", () => {
    expect(callsLead(calls("allowed", "denied"), { ...plain, more: true })).toBe(
      "In the last 7 days your agent made more than 2 tool calls. Of the ones below, the gateway refused 1.",
    );
    expect(callsLead(calls("allowed"), { ...plain, more: true })).toBe(
      "In the last 7 days your agent made more than 1 tool call. The gateway let these through.",
    );
  });

  it("counts and nothing else under a filter", () => {
    expect(callsLead(calls("denied", "denied"), { ...plain, filtered: true })).toBe(
      "In the last 7 days your agent made 2 tool calls like this.",
    );
  });
});

describe("small values", () => {
  it("writes a program as its makers do", () => {
    expect(clientName({ client: "claude-code", clientVersion: "2.1.0" })).toBe("Claude Code 2.1.0");
    expect(clientName({ client: "my-agent" })).toBe("my-agent");
    expect(clientName({})).toBe("");
  });

  it("writes sizes", () => {
    expect([0, 512, 1_400, 2_000_000].map(bytes)).toEqual(["0 B", "512 B", "1.4 kB", "2.0 MB"]);
  });

  it("asks for what was chosen and nothing else", () => {
    const range = { days: 1, from: "2026-12-23T00:00:00.000Z", to: "2026-12-24T00:00:00.000Z" };
    const path = callsPath({ range, server: "github", tool: "", decision: "all" });
    expect(path).toContain("server=github");
    expect(path).not.toMatch(/decision|tool=|user=/);
    expect(callsPath({ range, user: "entra:a", decision: "denied" })).toMatch(/user=entra%3Aa.*decision=denied/);
    expect(callsPath({ range, decision: "nonsense" })).not.toContain("decision");
    expect(path).not.toContain("session");
    expect(callsPath({ range, session: "s 1" })).toContain("session=s+1");
  });

  it("links to the calls of one session, whoever had it", () => {
    expect(sessionCallsHref("s 1")).toBe("/tools?show=calls&scope=all&session=s%201");
  });

  it("links to the calls of one server", () => {
    expect(callsHref("my server")).toBe("/tools?show=calls&server=my%20server");
    expect(callsHref()).toBe("/tools?show=calls");
  });
});

describe("the mock gateway", () => {
  const get = (role: string, query = "") => {
    const answer = createMock(() => Date.parse("2026-12-23T12:00:00Z"))({
      method: "GET",
      url: new URL(`http://mock/api/v1/mcp/calls${query}`),
      cookies: { mock_role: role },
      csrf: true,
      body: {},
    });
    return { status: answer.status, list: answer.body as ToolCallList };
  };

  it("gives a user their own calls and a viewer everybody's", () => {
    const mine = get("user");
    const all = get("viewer");
    expect(mine.list.items.length).toBeGreaterThan(0);
    expect(new Set(mine.list.items.map(({ user }) => user)).size).toBe(1);
    expect(all.list.items.length).toBeGreaterThan(mine.list.items.length);
  });

  it("narrows by server and decision", () => {
    const { list } = get("admin", "?server=github&decision=denied");
    expect(list.items.map(({ tool }) => tool)).toEqual(["delete_repository"]);
  });

  it("keeps a user from somebody else's calls", () => {
    expect(get("user", "?user=entra:someone").status).toBe(403);
  });
});
