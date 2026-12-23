import { describe, expect, it } from "vitest";
import { createMock } from "../mock/api.ts";
import type {
  AuditList,
  ClientAuthorization,
  ClientGrant,
  ClientGrantList,
  ClientRedirect,
} from "../src/lib/api/types.gen.ts";
import { destination, lasting, leavesComputer, sortedGrants, vouching } from "../src/lib/tool-clients.ts";
import { detailsOf } from "../src/views/audit.tsx";

describe("what the consent page says about a program", () => {
  it("only vouches for a name somebody else stands behind", () => {
    expect(vouching({ known: "entered" })).toMatchObject({ trusted: true });
    expect(vouching({ known: "document", clientId: "https://zed.dev/oauth/client.json" })).toEqual({
      trusted: true,
      text: "It describes itself at zed.dev, and the gateway read that page.",
    });
    expect(vouching({ known: "registered" }).trusted).toBe(false);
    // A value a newer gateway sends is not taken for a good one.
    expect(vouching({}).trusted).toBe(false);
    expect(vouching({ known: "document", clientId: "not an address" }).text).toContain("its own address");
  });

  it.each([
    [{ days: 30 }, "30 days"],
    [{ days: 1 }, "1 day"],
    [{ hours: 12 }, "12 hours"],
    [{ hours: 1 }, "1 hour"],
  ])("says how long a yes lasts: %o", (asked, want) => {
    expect(lasting(asked)).toBe(want);
  });

  it("names a website the answer goes to, and nothing else", () => {
    expect(destination("this computer")).toBe("To the program, on this computer.");
    expect(destination("the app that opens notes://")).toBe("To the app that opens notes://.");
    expect(destination("zed.dev")).toBe("To zed.dev, a website.");
    expect([undefined, "this computer", "the app that opens notes://", "zed.dev"].map(leavesComputer)).toEqual([
      false,
      false,
      false,
      true,
    ]);
  });

  it("lists the program used last first", () => {
    const grant = (client: string, usedAt: string) => ({ client, usedAt }) as ClientGrant;
    const sorted = sortedGrants([grant("b", "2026-01-01"), grant("c", "2026-03-01"), grant("a", "2026-01-01")]);
    expect(sorted.map(({ client }) => client)).toEqual(["c", "a", "b"]);
  });

  it("has words for what the audit log keeps about a program", () => {
    const details = detailsOf({ program: "Cursor", client: "cursor", redirect: "this computer", server: "github" }, 0);
    expect(details.map(({ name }) => name)).toEqual(["server", "program", "calls itself", "answered at"]);
  });
});

describe("the mock gateway", () => {
  const start = () => {
    const mock = createMock();
    return <T>(
      method: string,
      path: string,
      body: Record<string, unknown> = {},
      cookies: Record<string, string> = {},
    ) => {
      const answer = mock({ method, url: new URL(path, "http://localhost"), cookies, csrf: true, body });
      return { status: answer.status, body: answer.body as T };
    };
  };

  it("lets a person answer a program once, and lists what they allowed", () => {
    const call = start();
    const before = call<ClientGrantList>("GET", "/api/v1/mcp/clients").body;
    expect(before.enabled).toBe(true);

    const asked = call<ClientAuthorization>("GET", "/api/v1/mcp/authorizations/document").body;
    expect(asked).toMatchObject({ client: "Zed", serverTitle: "Linear", known: "document", allowed: true });

    const answer = call<ClientRedirect>("POST", "/api/v1/mcp/authorizations/document", { allow: true });
    expect(answer.body.redirect).toContain("result=allowed");
    expect(call("GET", "/api/v1/mcp/authorizations/document").status).toBe(404);
    expect(call("POST", "/api/v1/mcp/authorizations/document", { allow: true }).status).toBe(404);

    const after = call<ClientGrantList>("GET", "/api/v1/mcp/clients").body;
    expect(after.items).toHaveLength(before.items.length + 1);
    expect(call<AuditList>("GET", "/api/v1/audit").body.items[0]).toMatchObject({ action: "mcp.client.allow" });
  });

  it("refuses a yes for a server the person may not use, and takes a no", () => {
    const call = start();
    expect(call("POST", "/api/v1/mcp/authorizations/denied", { allow: true }).status).toBe(403);
    const answer = call<ClientRedirect>("POST", "/api/v1/mcp/authorizations/denied", { allow: false });
    expect(answer.body.redirect).toContain("result=denied");
  });

  it("shows only the reason for a request it won't put to anybody", () => {
    const asked = start()<ClientAuthorization>("GET", "/api/v1/mcp/authorizations/unknown").body;
    expect(asked.problem).toContain("doesn't know the program");
    expect(asked.client).toBeUndefined();
  });

  it("removes a program, and only an admin removes somebody else's", () => {
    const call = start();
    const own = call<ClientGrantList>("GET", "/api/v1/mcp/clients").body.items;
    const user = { mock_role: "user" };
    expect(call("GET", "/api/v1/mcp/clients?user=somebody", {}, user).status).toBe(403);

    expect(call("DELETE", `/api/v1/mcp/clients/${own[0].id}`, {}, user).status).toBe(200);
    expect(call<ClientGrantList>("GET", "/api/v1/mcp/clients").body.items).toHaveLength(own.length - 1);
    expect(call("DELETE", `/api/v1/mcp/clients/${own[0].id}`).status).toBe(404);
    expect(call<AuditList>("GET", "/api/v1/audit").body.items[0]).toMatchObject({ action: "mcp.client.revoke" });
  });

  it("says where programs can't sign in by themselves", () => {
    const list = start()<ClientGrantList>("GET", "/api/v1/mcp/clients", {}, { mock_without: "client-sign-in" }).body;
    expect(list).toEqual({ enabled: false, items: [] });
  });
});
