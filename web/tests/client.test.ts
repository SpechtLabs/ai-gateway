import { expect, test, vi } from "vitest";
import { type ApiError, mutate, parseJSON, request, withParams } from "@/lib/api/client";

function answer(status: number, body: string) {
  const mock = vi.fn(async () => new Response(body || null, { status }));
  vi.stubGlobal("fetch", mock);
  return mock;
}

test("lists that Go wrote as null become empty", () => {
  expect(parseJSON('{"items":null,"resetsAt":null,"run":{"differences":null}}')).toEqual({
    items: [],
    resetsAt: null,
    run: { differences: [] },
  });
});

test("errors keep the server's message and advice", async () => {
  answer(403, '{"message":"No.","advice":["Ask."]}');
  await expect(request("/x")).rejects.toMatchObject({ status: 403, message: "No.", advice: ["Ask."] });
});

test("errors that aren't JSON still say something", async () => {
  answer(502, "<html>");
  const error: ApiError = await request<never>("/x").catch((cause) => cause);
  expect(error.message).toContain("502");
  expect(error.advice).toHaveLength(1);
});

test("401 goes to the login and comes back", async () => {
  answer(401, "");
  const assign = vi.fn();
  vi.stubGlobal("window", { location: { pathname: "/sessions", search: "?q=a", assign } });
  request("/x");
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith("/auth/login?return=%2Fsessions%3Fq%3Da"));
});

test("changes carry the CSRF header", async () => {
  const mock = answer(204, "");
  await expect(mutate("DELETE", "/x")).resolves.toBeUndefined();
  expect(mock).toHaveBeenCalledWith("/x", expect.objectContaining({ headers: { "X-Aigw-Csrf": "1" } }));
});

test("withParams leaves out what is empty", () => {
  expect(withParams("/x", { q: "", scope: undefined, a: "b c" })).toBe("/x?a=b+c");
  expect(withParams("/x", {})).toBe("/x");
});
