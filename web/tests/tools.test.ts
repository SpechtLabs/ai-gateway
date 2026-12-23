import { describe, expect, it } from "vitest";
import { createMock } from "../mock/api.ts";
import type { ToolConnectionEnd, ToolConnectionStart, ToolServer, ToolServerList } from "../src/lib/api/types.gen.ts";
import { ending, lead, sorted, statusOf } from "../src/lib/tools.ts";

function server(key: string, status: string): ToolServer {
  return {
    key,
    title: key[0].toUpperCase() + key.slice(1),
    url: `https://gw.example/mcp/${key}`,
    signIn: "personal",
    status,
    tools: "open",
  };
}

describe("the order of the servers", () => {
  it("puts what needs the person first, then sorts by name", () => {
    const servers = [
      server("zed", "ready"),
      server("b", "connected"),
      server("c", "not_connected"),
      server("a", "connected"),
      server("d", "expired"),
    ];
    expect(sorted(servers).map(({ key }) => key)).toEqual(["d", "c", "a", "b", "zed"]);
  });

  it("takes a status it doesn't know for one that needs nothing", () => {
    expect(statusOf(server("a", "paused"))).toBe("ready");
  });
});

describe("the sentence that answers the page", () => {
  it.each([
    [[server("github", "connected"), server("docs", "ready")], "All 2 servers are ready to use."],
    [[server("github", "connected")], "Github is ready to use."],
    [[server("github", "connected"), server("linear", "not_connected")], "Linear waits for your sign-in."],
    [[server("sentry", "expired"), server("docs", "ready")], "Your sign-in at Sentry has ended."],
    [
      [server("sentry", "expired"), server("linear", "not_connected"), server("docs", "ready")],
      "2 of 3 servers wait for your sign-in.",
    ],
  ])("%#", (servers, want) => {
    expect(lead(servers)).toBe(want);
  });
});

describe("how a sign-in ended", () => {
  it("only calls a sign-in connected when the gateway said so", () => {
    for (const result of [null, "", "ok", "CONNECTED", "cancelled"]) {
      const { outcome, again } = ending(result, "Linear");
      expect(outcome).toBe("failed");
      expect(again).toBe(true);
    }
    expect(ending("connected", "Linear")).toMatchObject({ title: "Linear is connected", again: false });
  });

  it("has words for a server whose name it wasn't told", () => {
    expect(ending("refused").title).toBe("The server refused the sign-in");
    expect(ending("canceled").body).toContain("at the server");
  });
});

describe("the mock gateway", () => {
  const ask = (
    mock: ReturnType<typeof createMock>,
    method: string,
    path: string,
    cookies: Record<string, string> = {},
  ) => mock({ method, url: new URL(`http://mock${path}`), cookies, csrf: true, body: {} });

  it("lets a person without a role connect and disconnect their own sign-in", () => {
    const mock = createMock(() => Date.parse("2026-12-23T10:00:00Z"));
    const user = { mock_role: "user" };

    const start = ask(mock, "POST", "/api/v1/mcp/servers/linear/connection", user);
    expect(start.status).toBe(200);
    expect((start.body as ToolConnectionStart).url).toContain("/tools/connected?result=connected&server=linear");

    const list = ask(mock, "GET", "/api/v1/mcp/servers", user).body as ToolServerList;
    expect(list.items.find(({ key }) => key === "linear")?.status).toBe("connected");

    expect(ask(mock, "DELETE", "/api/v1/mcp/servers/linear/connection", user).body).toEqual({
      removed: true,
      revoked: true,
    } satisfies ToolConnectionEnd);
    expect(ask(mock, "DELETE", "/api/v1/mcp/servers/github/connection", user).body).toEqual({
      removed: true,
      revoked: false,
    } satisfies ToolConnectionEnd);
  });

  it("refuses what there is nothing to sign in to", () => {
    const mock = createMock();
    expect(ask(mock, "POST", "/api/v1/mcp/servers/handbook/connection").status).toBe(409);
    expect(ask(mock, "POST", "/api/v1/mcp/servers/payroll/connection").status).toBe(404);
  });

  it("connects nothing when the person says no", () => {
    const mock = createMock();
    const start = ask(mock, "POST", "/api/v1/mcp/servers/linear/connection", { mock_consent: "canceled" });
    expect((start.body as ToolConnectionStart).url).toContain("result=canceled");
    const list = ask(mock, "GET", "/api/v1/mcp/servers").body as ToolServerList;
    expect(list.items.find(({ key }) => key === "linear")?.status).toBe("not_connected");
  });
});
