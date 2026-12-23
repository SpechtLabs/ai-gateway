import { describe, expect, it } from "vitest";
import { createMock } from "../mock/api.ts";
import type {
  ControlledServer,
  PersonConnection,
  PersonConnectionList,
  ToolControl,
  ToolDisconnection,
  ToolServer,
  ToolServerList,
  ToolSession,
  ToolSessionList,
} from "../src/lib/api/types.gen.ts";
import {
  controlLead,
  disconnectionSentences,
  list,
  matchingPeople,
  sessionSentence,
  signedIn,
  sortedServers,
  sortedSessions,
  typedOff,
} from "../src/lib/tool-control.ts";
import { lead } from "../src/lib/tools.ts";

const server = (key: string, more: Partial<ControlledServer> = {}): ControlledServer => ({
  key,
  title: key[0].toUpperCase() + key.slice(1),
  signIn: "personal",
  connected: 0,
  ...more,
});
const stop = { at: "2026-12-23T10:00:00Z", by: "entra:ada", reason: "leak" };

describe("the sentence above the switches", () => {
  it.each([
    [{ servers: [] }, "This gateway has no MCP servers."],
    [{ servers: [server("github")] }, "The server is on."],
    [{ servers: [server("github"), server("linear")] }, "All 2 servers are on."],
    [
      { servers: [server("github"), server("linear", { disabled: stop })] },
      "Linear is switched off. The other server is on.",
    ],
    [
      { servers: [server("github"), server("linear", { disabled: stop }), server("sentry")] },
      "Linear is switched off. The other 2 are on.",
    ],
    [
      { servers: [server("github", { disabled: stop }), server("linear", { disabled: stop }), server("sentry")] },
      "2 of 3 servers are switched off.",
    ],
    [{ off: stop, servers: [server("github")] }, "MCP is switched off. Nobody reaches a server through the gateway."],
  ] as [ToolControl, string][])("%#", (control, want) => {
    expect(controlLead(control)).toBe(want);
  });
});

describe("what a person reads on their own page", () => {
  const mine = (key: string, off = false): ToolServer => ({
    key,
    title: key[0].toUpperCase() + key.slice(1),
    url: "",
    signIn: "personal",
    status: "connected",
    tools: "open",
    off: off ? stop : undefined,
  });

  it.each([
    [[mine("github", true)], "Github is switched off."],
    [[mine("github", true), mine("linear", true)], "Every server is switched off."],
    [[mine("github", true), mine("linear")], "Github is switched off. Linear is ready to use."],
    [
      [mine("github", true), mine("linear", true), mine("sentry"), mine("docs")],
      "2 servers are switched off. All 2 servers are ready to use.",
    ],
  ])("%#", (servers, want) => {
    expect(lead(servers)).toBe(want);
  });
});

describe("the words in a row", () => {
  it("says how many people a switch with sign-ins removes", () => {
    expect(signedIn(server("docs", { signIn: "shared", connected: 0 }))).toBe("Nobody signs in here themselves");
    expect(signedIn(server("github"))).toBe("Nobody is signed in");
    expect(signedIn(server("github", { connected: 1 }))).toBe("1 person is signed in");
    expect(signedIn(server("github", { connected: 41 }))).toBe("41 people are signed in");
  });

  it("says what a session did", () => {
    const session = (calls: number, denied: number) => sessionSentence({ calls, denied } as ToolSession);
    expect(session(1, 0)).toBe("1 call, none refused");
    expect(session(212, 3)).toBe("212 calls, 3 refused");
    expect(session(4, 4)).toBe("4 calls, all refused");
  });

  it("puts the sessions that still run first, the newest call first", () => {
    const session = (id: string, last: string, ended = false) =>
      ({ session: id, last, ended: ended ? stop : undefined }) as ToolSession;
    const sorted = sortedSessions([
      session("ended-new", "2026-12-23T11:00:00Z", true),
      session("old", "2026-12-23T08:00:00Z"),
      session("new", "2026-12-23T10:00:00Z"),
    ]);
    expect(sorted.map(({ session: id }) => id)).toEqual(["new", "old", "ended-new"]);
  });

  it("puts what is off first, then sorts by name", () => {
    const sorted = sortedServers([server("sentry"), server("linear", { disabled: stop }), server("github")]);
    expect(sorted.map(({ key }) => key)).toEqual(["linear", "github", "sentry"]);
  });

  it("finds people by name or ID", () => {
    const people = [{ user: "entra:1", userName: "Eva Example" }, { user: "entra:2" }] as PersonConnection[];
    expect(matchingPeople(people, " eva ").map(({ user }) => user)).toEqual(["entra:1"]);
    expect(matchingPeople(people, "ENTRA:2").map(({ user }) => user)).toEqual(["entra:2"]);
    expect(matchingPeople(people, "")).toHaveLength(2);
    expect(matchingPeople(people, "nobody")).toHaveLength(0);
  });

  it("joins names as a sentence does", () => {
    expect(list([])).toBe("");
    expect(list(["A"])).toBe("A");
    expect(list(["A", "B"])).toBe("A and B");
    expect(list(["A", "B", "C"])).toBe("A, B and C");
  });
});

describe("the phrase before everything goes off", () => {
  it.each([
    ["switch off", true],
    ["  Switch Off ", true],
    ["switch", false],
    ["switch  off", false],
    ["", false],
  ])("%j", (text, want) => {
    expect(typedOff(text)).toBe(want);
  });
});

describe("what cutting a person off did", () => {
  const title = (key: string) => key.toUpperCase();

  it("never says a server confirmed when it didn't", () => {
    const lines = disconnectionSentences(
      {
        removed: [
          { server: "github", revoked: true },
          { server: "sentry", revoked: false },
        ],
      },
      "Eva",
      title,
    );
    expect(lines).toEqual([
      "Every replica closes what Eva has open within 2 seconds.",
      "The gateway deleted their sign-in at GITHUB, and the server confirmed that it no longer accepts it.",
      "The gateway deleted their sign-in at SENTRY. That server did not confirm: their consent still stands there, and only they can remove it.",
    ]);
  });

  it("says so when there was nothing to delete", () => {
    expect(disconnectionSentences({ removed: [] }, "Eva", title)).toEqual([
      "Every replica closes what Eva has open within 2 seconds.",
      "They had no sign-in to delete.",
    ]);
  });
});

describe("the mock gateway", () => {
  const start = () => {
    const mock = createMock(() => Date.parse("2026-12-23T12:00:00Z"));
    return (role: string, method: string, path: string, body: Record<string, unknown> = {}) => {
      const answer = mock({
        method,
        url: new URL(`http://mock/api/v1/mcp/${path}`),
        cookies: { mock_role: role },
        csrf: true,
        body,
      });
      return { status: answer.status, body: answer.body as unknown };
    };
  };

  it("shows the switches to viewers, and lets only admins pull them", () => {
    const call = start();
    expect(call("user", "GET", "control").status).toBe(403);
    expect(call("user", "GET", "sessions").status).toBe(403);
    expect(call("user", "GET", "connections").status).toBe(403);
    expect(call("viewer", "GET", "control").status).toBe(200);
    expect(call("viewer", "PUT", "control/off", { reason: "x" }).status).toBe(403);
    expect(call("viewer", "PUT", "servers/github/disabled", { reason: "x" }).status).toBe(403);
    expect(call("user", "PUT", "servers/github/disabled", { reason: "x" }).status).toBe(403);
    expect(call("viewer", "POST", "disconnections", { user: "x" }).status).toBe(403);
    expect(call("viewer", "POST", "sessions/endings", { session: "x" }).status).toBe(403);
    expect(call("admin", "PUT", "control/off", { reason: " " }).status).toBe(400);
  });

  it("switches everything off and on, and tells people why without naming who", () => {
    const call = start();
    const off = call("admin", "PUT", "control/off", { reason: "Incident 42" }).body as ToolControl;
    expect(off.off?.reason).toBe("Incident 42");

    const mine = call("user", "GET", "servers").body as ToolServerList;
    expect(mine.items.every((item) => item.off?.reason === "Incident 42" && !item.off.by)).toBe(true);
    const theirs = call("viewer", "GET", "servers").body as ToolServerList;
    expect(theirs.items.every((item) => Boolean(item.off?.by))).toBe(true);

    const on = call("admin", "DELETE", "control/off").body as ToolControl;
    expect(on.off).toBeUndefined();
    // A server that was off by itself stays off.
    expect(on.servers.filter((item) => item.disabled).map((item) => item.key)).toEqual(["linear"]);
  });

  it("switches a server off with everyone's sign-in, and on again without them", () => {
    const call = start();
    const before = (call("admin", "GET", "control").body as ToolControl).servers.find((item) => item.key === "github");
    expect(before?.connected).toBeGreaterThan(0);

    const off = call("admin", "PUT", "servers/github/disabled", { reason: "leak", disconnect: true })
      .body as ToolControl;
    expect(off.disconnected).toBe(before?.connected);
    expect(off.servers.find((item) => item.key === "github")).toMatchObject({
      connected: 0,
      disabled: { reason: "leak" },
    });

    const on = call("admin", "DELETE", "servers/github/disabled").body as ToolControl;
    expect(on.servers.find((item) => item.key === "github")).toMatchObject({ connected: 0 });
    expect(on.servers.find((item) => item.key === "github")?.disabled).toBeUndefined();
    expect(call("admin", "PUT", "servers/payroll/disabled", { reason: "x" }).status).toBe(404);
  });

  it("cuts one person off, and says which server did not confirm", () => {
    const call = start();
    const people = call("viewer", "GET", "connections?server=sentry").body as PersonConnectionList;
    expect(people.items.length).toBeGreaterThan(0);
    const { user } = people.items[0];

    const done = call("admin", "POST", "disconnections", { user }).body as ToolDisconnection;
    expect(done.removed.find((gone) => gone.server === "sentry")?.revoked).toBe(false);
    expect(done.removed.find((gone) => gone.server === "github")?.revoked).toBe(true);

    const after = call("viewer", "GET", "connections").body as PersonConnectionList;
    expect(after.items.some((held) => held.user === user)).toBe(false);
  });

  it("ends a session once", () => {
    const call = start();
    const sessions = (call("viewer", "GET", "sessions").body as ToolSessionList).items;
    const running = sessions.find((item) => !item.ended);
    expect(running).toBeDefined();
    expect(call("admin", "POST", "sessions/endings", { session: running?.session, reason: "loop" }).status).toBe(200);

    const after = (call("viewer", "GET", "sessions").body as ToolSessionList).items;
    expect(after.find((item) => item.session === running?.session)?.ended?.reason).toBe("loop");
  });
});
