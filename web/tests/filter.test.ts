import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, test } from "vitest";
import type { Session, UsageEvent } from "@/lib/api/types.gen";
import { complete } from "@/lib/filter/complete";
import { both, equals, quote, since, tokenize, unquote } from "@/lib/filter/language";
import { dollarsToMicros } from "@/lib/money";
import { emptyUsage } from "@/lib/usage";
import { FilterError, matchesEvent, matchesSession, parseFilter, properties } from "../mock/filter";

// The server runs the same cases against Postgres.
const shared = JSON.parse(
  readFileSync(join(import.meta.dirname, "../../pkg/store/postgres/testdata/search-cases.json"), "utf8"),
) as {
  events: UsageEvent[];
  match: { filter: string; events: string[] | null; sessions: string[] }[];
};

const now = Date.parse("2026-12-17T12:00:00Z");
const events = shared.events.map((event) => ({ ...event, usage: emptyUsage() }));

const sessions: Session[] = [...Map.groupBy(events, (event) => event.session ?? "")].map(([id, own]) => ({
  id,
  user: own[0].user,
  userName: own[0].userName,
  client: own[0].client,
  models: own.map(({ model }) => model),
  startedAt: own[0].startedAt,
  endedAt: new Date(Math.max(...own.map((event) => Date.parse(event.startedAt) + event.durationMillis))).toISOString(),
  requests: own.length,
  errors: own.filter(({ status }) => status >= 400).length,
  usage: emptyUsage(),
  costMicros: own.reduce((sum, event) => sum + event.costMicros, 0),
}));

describe("the mock finds what the server finds", () => {
  test.each(shared.match)("$filter", ({ filter, events: wanted, sessions: wantedSessions }) => {
    const parsed = parseFilter(filter, now);
    if (wanted === null) {
      expect(() => events.filter((event) => matchesEvent(parsed, event))).toThrow(FilterError);
    } else {
      expect(events.filter((event) => matchesEvent(parsed, event)).map(({ requestId }) => requestId)).toEqual(wanted);
    }
    const found = sessions.filter((session) =>
      matchesSession(
        parsed,
        session,
        events.filter((event) => event.session === session.id),
      ),
    );
    expect(found.map(({ id }) => id).sort()).toEqual([...wantedSessions].sort());
  });

  test.each(['model = "opus"', "nope == 1", 'model == "opus', "(error", "duration > 5x"])("%s is refused", (filter) => {
    expect(() => parseFilter(filter, now)).toThrow(FilterError);
  });

  test("every example of a property parses", () => {
    for (const { example } of properties) expect(() => parseFilter(example, now)).not.toThrow();
  });
});

describe("tokenize", () => {
  test("splits a filter into words", () => {
    expect(tokenize('model contains "a b" && cost>=1.5 || !error').map(({ kind, text }) => `${kind} ${text}`)).toEqual([
      "name model",
      "operator contains",
      'string "a b"',
      "operator &&",
      "name cost",
      "operator >=",
      "number 1.5",
      "operator ||",
      "operator !",
      "name error",
    ]);
  });

  test("keeps an open string as one word", () => {
    expect(tokenize('user == "eva e')).toMatchObject([{}, {}, { kind: "string", closed: false }]);
  });

  test("quotes so that the value comes back", () => {
    expect(unquote(quote('a "b" \\ c'))).toBe('a "b" \\ c');
  });
});

describe("links", () => {
  test("combine filters", () => {
    expect(both("", 'model == "a"')).toBe('model == "a"');
    expect(both("error || cost > 1", equals("client", "codex"))).toBe('(error || cost > 1) && client == "codex"');
    expect(equals("groups", "sales")).toBe('"sales" in groups');
    expect(since("2026-12-01")).toBe('started >= datetime("2026-12-01")');
  });
});

describe("complete", () => {
  const known = { model: ["claude-opus-5-5", "claude-haiku-5-5"] };
  const labels = (text: string, caret = text.length) =>
    complete(text, caret, properties, known).items.map(({ label }) => label);

  test("offers properties where a condition starts", () => {
    expect(labels("")).toContain("model");
    expect(labels("mo")).toEqual(["model", "requested_model"]);
    expect(labels("error && sta")).toEqual(["status", "started", "session.started"]);
    expect(labels("!(cos")).toEqual(["cost", "session.cost"]);
  });

  test("offers the operators that fit the property", () => {
    expect(labels("model ")).toEqual(["==", "!=", "contains", "startswith", "endswith", "like", "in"]);
    expect(labels("duration ")).toEqual([">", "<", ">=", "<="]);
    expect(labels("model co")).toEqual(["contains"]);
    expect(labels("error ")).toEqual(["&&", "||"]);
    expect(labels("cost > 1 ")).toEqual(["&&", "||"]);
  });

  test("offers values that contain the text", () => {
    expect(labels("model == ")).toEqual(["claude-opus-5-5", "claude-haiku-5-5"]);
    expect(labels('model contains "hai')).toEqual(["claude-haiku-5-5"]);
    expect(labels("status == ")).toContain("429");
    expect(labels("started > ")).toContain("ago(1h)");
  });

  test("replaces the word at the caret", () => {
    const completion = complete('modl == "x"', 4, properties, known);
    expect([completion.from, completion.to]).toEqual([0, 4]);
    const inString = complete('model == "opu', 13, properties, known);
    expect(inString.items[0].insert).toBe('"claude-opus-5-5" ');
    expect(inString.from).toBe(9);
  });
});

test("dollarsToMicros doesn't round", () => {
  expect(dollarsToMicros("0.1")).toBe(100_000);
  expect(dollarsToMicros("1.234567")).toBe(1_234_567);
  expect(dollarsToMicros("$50")).toBe(50_000_000);
  expect(dollarsToMicros("1e3")).toBeUndefined();
  expect(dollarsToMicros("-1")).toBeUndefined();
});
