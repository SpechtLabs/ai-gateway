import { describe, expect, test } from "vitest";
import type { Session, UsageEvent } from "@/lib/api/types.gen";
import { complete } from "@/lib/query/complete";
import { matchesEvent, matchesSession } from "@/lib/query/evaluate";
import { dollarsToMicros, parseQuery, quote, withFilter } from "@/lib/query/grammar";
import cases from "../testdata/query-cases.json";

describe("parseQuery", () => {
  test.each(cases.parse)("$query", ({ query, terms, errorAt }) => {
    const parsed = parseQuery(query);
    if (errorAt) {
      expect(parsed.errors.map(({ start, end }) => [start, end])).toEqual([errorAt]);
      expect(parsed.errors[0].message).toMatch(/\.$/);
    } else {
      expect(parsed).toEqual({ terms, errors: [] });
    }
  });
});

describe("matching", () => {
  const events = cases.events as UsageEvent[];
  const sessions = [...Map.groupBy(events, (event) => event.session ?? "")].map(([id, own]) => ({
    events: own,
    session: {
      id,
      user: own[0].user,
      userName: own[0].userName,
      startedAt: own[0].startedAt,
      endedAt: new Date(
        Math.max(...own.map(({ startedAt, durationMillis }) => Date.parse(startedAt) + durationMillis)),
      ).toISOString(),
      costMicros: own.reduce((sum, { costMicros }) => sum + costMicros, 0),
    } as Session,
  }));

  test.each(cases.match)("$query", ({ query, events: wantEvents, sessions: wantSessions }) => {
    const { terms } = parseQuery(query);
    expect(events.filter((event) => matchesEvent(terms, event)).map(({ requestId }) => requestId)).toEqual(wantEvents);
    expect(
      sessions
        .filter(({ session, events: own }) => matchesSession(terms, session, own))
        .map(({ session }) => session.id),
    ).toEqual(wantSessions);
  });
});

test.each(["opus", "Eva Example", "entra:12", 'a "b" \\c', "a,b", "a\\b"])("quote keeps %s", (value) => {
  expect(parseQuery(`user:${quote(value)}`).terms).toEqual([{ field: "user", any: [value] }]);
  expect(parseQuery(quote(value)).terms).toEqual([{ field: "text", value }]);
});

test("withFilter replaces the filter and keeps the rest as it was typed", () => {
  expect(withFilter('model:opus user:"Eva Example" x', "model", "gpt 6")).toBe('user:"Eva Example" x model:"gpt 6"');
  expect(withFilter("model:opus x", "model")).toBe("x");
});

test("dollarsToMicros doesn't round", () => {
  expect(dollarsToMicros("0.1")).toBe(100_000);
  expect(dollarsToMicros("1.234567")).toBe(1_234_567);
  expect(dollarsToMicros("$50")).toBe(50_000_000);
  expect(dollarsToMicros("1e3")).toBeUndefined();
  expect(dollarsToMicros("-1")).toBeUndefined();
});

describe("complete", () => {
  const known = { model: ["claude-opus-5-5", "gpt-6.2-sol"], client: ["codex"] };
  const now = new Date("2026-12-17T10:00:00Z");
  const apply = (query: string, caret = query.length) => {
    const { from, to, items } = complete(query, caret, known, now);
    return items.map(({ insert }) => query.slice(0, from) + insert + query.slice(to));
  };

  test("offers fields at the start of a word", () => {
    expect(apply("cost:>1 mo")).toEqual(["cost:>1 model:"]);
    expect(apply("").length).toBe(11);
  });
  test("keeps the value when the field is edited", () => {
    expect(apply("mo:opus", 2)).toEqual(["model:opus"]);
  });
  test("offers values that contain the text", () => {
    expect(apply("model:opus")).toEqual(["model:claude-opus-5-5"]);
    expect(apply("model:opus,so")).toEqual(["model:opus,gpt-6.2-sol"]);
    expect(apply("after:")[1]).toBe("after:2026-12-16");
  });
  test("offers nothing for unknown fields", () => {
    expect(apply("foo:b")).toEqual([]);
  });
});
