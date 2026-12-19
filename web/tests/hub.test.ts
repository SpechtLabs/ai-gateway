import { expect, test } from "vitest";
import { createMock } from "../mock/api";
import { notices } from "../src/components/attention";
import { rank } from "../src/components/palette";
import type { Budget, Discovery, Model, ModelList, UsageSummary, UsageSummaryRow } from "../src/lib/api/types.gen";
import { csvCell, toCsv } from "../src/lib/csv";
import { layoutFlow } from "../src/lib/flow";
import { dailyPace, forecast } from "../src/lib/forecast";
import { availability, byVendor, matches, rate, requestCost } from "../src/lib/models";
import { claudeSettings, codexConfig, curl, python } from "../src/lib/snippets";
import { emptyUsage } from "../src/lib/usage";

const now = Date.parse("2026-12-17T12:00:00Z");
const day = 86_400_000;
const mock = createMock(() => now);

function get<T>(path: string, role = "admin"): T {
  const answer = mock({
    method: "GET",
    url: new URL(path, "http://localhost"),
    cookies: { mock_role: role },
    csrf: true,
    body: {},
  });
  expect(answer.status).toBe(200);
  return answer.body as T;
}

const model = (fields: Partial<Model>): Model => ({ name: "m", displayName: "M", allowed: true, ...fields });
const row = (key: Record<string, string>, costMicros: number): UsageSummaryRow => ({
  key,
  costMicros,
  requests: 1,
  errors: 0,
  durationMillis: 0,
  firstByteMillis: 0,
  usage: emptyUsage(),
});

test("the hub shows a user what is locked, and only operators where a model runs", () => {
  const mine = get<ModelList>("/api/v1/models", "user").items;
  const all = get<ModelList>("/api/v1/models?all=true", "user").items;
  expect(mine.every(({ allowed }) => allowed)).toBe(true);
  expect(all.filter(({ allowed }) => !allowed).map(({ name }) => name)).toEqual(["claude-fable-5-2"]);
  expect(all.flatMap(({ route }) => route ?? []).some(({ modelId, pool }) => modelId || pool)).toBe(false);

  const operator = get<ModelList>("/api/v1/models?all=true").items;
  expect(operator.every(({ allowed }) => allowed)).toBe(true);
  expect(operator.find(({ name }) => name === "gpt-6.1-sol")?.route?.[0]).toMatchObject({
    upstream: "bedrock",
    pool: { limit: 2_000_000 },
  });
});

test("the connect document and hourly totals", () => {
  expect(get<Discovery>("/api/v1/connect", "user").signIn?.clientId).toBeTruthy();
  const hours = get<UsageSummary>("/api/v1/usage/summary?groupBy=hour,upstream").items;
  expect(hours.length).toBeGreaterThan(24);
  expect(hours.every(({ key }) => /T\d\d:00:00Z$/.test(key.hour) && !Number.isNaN(Date.parse(key.hour)))).toBe(true);
  expect(hours.map(({ key }) => key.hour)).toEqual(hours.map(({ key }) => key.hour).sort());
  expect(
    hours.some(({ firstByteMillis, durationMillis }) => firstByteMillis > 0 && durationMillis >= firstByteMillis),
  ).toBe(true);
});

test("prices read like a price list", () => {
  expect([5, 2.5, 0.5, 0.075, 0, 12].map(rate)).toEqual(["$5", "$2.50", "$0.50", "$0.075", "$0", "$12"]);
});

test("a request costs what its tier says", () => {
  const price = {
    input: 2,
    output: 10,
    cacheRead: 0.2,
    cacheWrite: 2.5,
    tiers: [{ aboveInputTokens: 200_000, input: 4, output: 15, cacheRead: 0.4, cacheWrite: 5 }],
  };
  expect(requestCost(price, 100_000, 10_000)).toBeCloseTo(0.3);
  expect(requestCost(price, 100_000, 0, 150_000)).toBeCloseTo(0.4 + 0.06);
  expect(requestCost(price, 300_000, 10_000)).toBeCloseTo(1.2 + 0.15);
  expect(requestCost({ ...price, free: true }, 300_000, 10_000)).toBe(0);
});

test("availability follows access first, then the route", () => {
  const soon = new Date(now + 60_000).toISOString();
  const past = new Date(now - 60_000).toISOString();
  const step = { upstream: "a", type: "t", residency: "eu", retention: "none" };
  expect(availability(model({ allowed: false, route: [step] }), now)).toBe("locked");
  expect(availability(model({ route: [step, step] }), now)).toBe("open");
  expect(availability(model({ route: [{ ...step, skippedUntil: soon }, step] }), now)).toBe("degraded");
  expect(availability(model({ route: [{ ...step, skippedUntil: soon }] }), now)).toBe("down");
  expect(availability(model({ route: [{ ...step, skippedUntil: past }] }), now)).toBe("open");
  expect(availability(model({}), now)).toBe("open");
});

test("models are found by any of their names and grouped by maker", () => {
  const sonnet = model({
    name: "claude-sonnet-5-5",
    displayName: "Claude Sonnet 5.5",
    vendor: "Anthropic",
    aliases: ["sonnet-latest"],
  });
  expect(["", "sonnet", "ANTHROPIC 5.5", "latest"].map((text) => matches(sonnet, text))).toEqual([
    true,
    true,
    true,
    true,
  ]);
  expect(matches(sonnet, "sonnet gpt")).toBe(false);

  const groups = byVendor([
    model({ name: "auto", auto: { default: "x" } }),
    model({ name: "odd" }),
    model({ name: "a", vendor: "OpenAI" }),
    sonnet,
    model({ name: "b", vendor: "Anthropic" }),
  ]);
  expect(groups.map(({ vendor, models }) => [vendor, models.length])).toEqual([
    ["Anthropic", 2],
    ["OpenAI", 1],
    ["Other", 1],
    ["Routers", 1],
  ]);
});

test("snippets use the format a model speaks", () => {
  const claude = { name: "claude-opus-5-5", formats: ["messages", "responses"] };
  const gpt = { name: "gpt-6.2-sol", formats: ["responses", "chat"] };
  expect(curl("https://gw", claude)).toContain("https://gw/v1/messages");
  expect(curl("https://gw", gpt)).toContain("https://gw/v1/responses");
  expect(curl("https://gw", { name: "old", formats: ["chat"] })).toContain("/v1/chat/completions");
  expect(python("https://gw", claude)).toContain('anthropic.Anthropic(base_url="https://gw"');
  expect(python("https://gw", gpt)).toContain('OpenAI(base_url="https://gw/v1"');
  for (const text of [curl("https://gw", claude), python("https://gw", gpt)])
    expect(text).not.toMatch(/sk-|api[_-]?key\s*=\s*"/i);
  expect(JSON.parse(claudeSettings("https://gw"))).toMatchObject({
    apiKeyHelper: "aigw token",
    env: { ANTHROPIC_BASE_URL: "https://gw" },
  });
  expect(codexConfig("https://gw")).toContain('base_url = "https://gw/v1"');
});

test("the pace leaves today out, and a budget says when it ends", () => {
  const rows = [
    row({ day: "2026-12-16" }, 7_000_000),
    row({ day: "2026-12-12" }, 7_000_000),
    row({ day: "2026-12-17" }, 90_000_000),
    row({ day: "2026-12-01" }, 90_000_000),
  ];
  expect(dailyPace(rows, now)).toBe(2_000_000);

  const budget: Budget = {
    name: "weekly",
    spentMicros: 4_000_000,
    limitMicros: 10_000_000,
    resetsAt: new Date(now + 5 * day).toISOString(),
  };
  expect(forecast(budget, 2_000_000, now)).toEqual({ runsOutAt: now + 3 * day, beforeReset: true });
  expect(forecast(budget, 1_000_000, now)?.beforeReset).toBe(false);
  expect(forecast(budget, 0, now)).toBeUndefined();
  expect(forecast({ ...budget, unlimited: true }, 2_000_000, now)).toBeUndefined();
  expect(forecast({ ...budget, spentMicros: 10_000_000 }, 2_000_000, now)).toBeUndefined();
});

test("notices name what needs attention, worst first, and only for models the person uses", () => {
  const step = { upstream: "a", type: "t", residency: "eu", retention: "none" };
  const models = [
    model({
      name: "used",
      route: [{ ...step, skippedUntil: new Date(now + 60_000).toISOString() }, step],
      retires: "2027-01-10",
    }),
    model({ name: "unused", route: [{ ...step, skippedUntil: new Date(now + 60_000).toISOString() }] }),
  ];
  const budgets: Budget[] = [
    {
      name: "weekly",
      spentMicros: 4_000_000,
      limitMicros: 10_000_000,
      resetsAt: new Date(now + 5 * day).toISOString(),
    },
    { name: "spent", spentMicros: 5, limitMicros: 5 },
    {
      name: "fable",
      models: "fable",
      spentMicros: 4_000_000,
      limitMicros: 10_000_000,
      resetsAt: new Date(now + 5 * day).toISOString(),
    },
  ];
  const found = notices(budgets, models, [row({ model: "used" }, 1)], 2_000_000, now);
  expect(found.map(({ id }) => id)).toEqual(["budget-spent", "budget-weekly", "failover-used", "retires-used"]);
  expect(notices([], models, [], 0, now)).toEqual([]);
});

test("CSV keeps spreadsheets from running a cell", () => {
  expect(["plain", 'say "hi"', "a,b", "=SUM(A1)", "-1+1", "@x"].map(csvCell)).toEqual([
    "plain",
    '"say ""hi"""',
    '"a,b"',
    "'=SUM(A1)",
    "'-1+1",
    "'@x",
  ]);
  expect(
    toCsv(
      ["a", "b"],
      [
        [1, undefined],
        ["x", -2],
      ],
    ),
  ).toBe("a,b\r\n1,\r\nx,-2");
});

test("the flow keeps every dollar and folds small names together", () => {
  const rows = [
    row({ client: "claude-code", model: "opus", upstream: "bedrock" }, 60),
    row({ client: "claude-code", model: "sonnet", upstream: "bedrock" }, 20),
    row({ client: "codex", model: "gpt", upstream: "foundry" }, 15),
    row({ client: "curl", model: "gpt", upstream: "foundry" }, 5),
  ];
  const flow = layoutFlow(rows, ["client", "model", "upstream"], 2);
  expect(flow.total).toBe(100);
  expect(flow.columns.map((column) => column.map(({ name, value }) => [name, value]))).toEqual([
    [
      ["claude-code", 80],
      ["others", 20],
    ],
    [
      ["opus", 60],
      ["others", 40],
    ],
    [
      ["bedrock", 80],
      ["foundry", 20],
    ],
  ]);
  for (const column of flow.columns) {
    expect(column.reduce((sum, { value }) => sum + value, 0)).toBe(100);
    const last = column.at(-1);
    expect((last?.top ?? 0) + (last?.height ?? 0)).toBeLessThanOrEqual(1 + 1e-9);
  }
  for (const pair of [0, 1]) {
    expect(flow.links.filter(({ from }) => from.column === pair).reduce((sum, { value }) => sum + value, 0)).toBe(100);
  }
  // No band reaches past the node it belongs to.
  for (const link of flow.links) {
    expect(link.fromTop + link.fromHeight).toBeLessThanOrEqual(link.from.top + link.from.height + 1e-9);
    expect(link.toTop + link.toHeight).toBeLessThanOrEqual(link.to.top + link.to.height + 1e-9);
  }
  expect(layoutFlow([], ["client"]).columns).toEqual([]);
});

test("the palette wants every word and prefers names that start with the first", () => {
  const entry = (label: string, words: string) => ({
    id: label,
    group: "Go to" as const,
    label,
    icon: (() => null) as never,
    words,
    run: () => {},
  });
  const entries = [
    entry("Audit log", "audit log what admins changed"),
    entry("Models", "models what you can use"),
    entry("Usage", "usage spend of everyone models"),
  ];
  expect(rank(entries, "").length).toBe(3);
  expect(rank(entries, "mod").map(({ label }) => label)).toEqual(["Models", "Usage"]);
  expect(rank(entries, "log admins").map(({ label }) => label)).toEqual(["Audit log"]);
  expect(rank(entries, "nothing")).toEqual([]);
});
