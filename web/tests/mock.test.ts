import { expect, test } from "vitest";
import { createMock } from "../mock/api";

const now = Date.parse("2026-12-17T12:00:00Z");
const mock = createMock(() => now);

function call(method: string, path: string, cookies: Record<string, string> = {}, csrf = true) {
  return mock({ method, url: new URL(path, "http://localhost"), cookies, csrf, body: { reason: "test" } });
}

test.each([
  ["GET", "/api/v1/me", "", 200],
  ["GET", "/api/v1/budgets/me", "user", 200],
  ["GET", "/api/v1/usage/summary?groupBy=day,model", "user", 200],
  ["GET", "/api/v1/usage/summary?q=nope:1", "", 400],
  ["GET", "/api/v1/usage/summary?q=error+%26%26+cost+%3E+0.1", "", 200],
  ["GET", "/api/v1/usage/events?q=session.cost+%3E+1", "", 400],
  ["GET", "/api/v1/sessions?q=session.cost+%3E+1", "", 200],
  ["GET", "/api/v1/filter/properties", "user", 200],
  ["GET", "/api/v1/sessions?sort=cost", "user", 200],
  ["GET", "/api/v1/sessions/nope", "", 404],
  ["GET", "/api/v1/users", "user", 403],
  ["GET", "/api/v1/users/entra%3A00000000-0000-4000-8000-000000000001", "viewer", 200],
  ["GET", "/api/v1/users/nope", "viewer", 404],
  ["GET", "/api/v1/users/entra%3A1/budgets", "viewer", 200],
  ["POST", "/api/v1/users/nope/block", "viewer", 403],
  ["POST", "/api/v1/users/nope/block", "admin", 404],
  ["GET", "/api/v1/nope", "", 404],
])("%s %s as %s answers %i", (method, path, role, status) => {
  expect(call(method, path, role ? { mock_role: role } : {}).status).toBe(status);
});

test("changes need the CSRF header", () => {
  expect(call("DELETE", "/api/v1/grants/x", {}, false).status).toBe(403);
});

test("events page through without gaps", () => {
  const first = call("GET", "/api/v1/usage/events?order=desc&limit=3").body as {
    items: { cursor: number }[];
    nextCursor: number;
  };
  const second = call("GET", `/api/v1/usage/events?order=desc&limit=3&cursor=${first.nextCursor}`).body as typeof first;
  const cursors = [...first.items, ...second.items].map(({ cursor }) => cursor);
  expect(cursors).toEqual(Array.from({ length: 6 }, (_, index) => cursors[0] - index));
});
