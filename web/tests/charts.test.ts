import { expect, test } from "vitest";
import { createMock } from "../mock/api";
import type {
  AuditList,
  BudgetList,
  HealthReport,
  Me,
  SessionList,
  UpstreamList,
  UsageEvent,
  UsageEventList,
  UsageSummary,
  UsageSummaryRow,
} from "../src/lib/api/types.gen";
import { during } from "../src/lib/filter/language";
import { crossingsOf, layoutFlow, traceFlow } from "../src/lib/flow";
import {
  failedOf,
  kindOf,
  refusalReason,
  refusedOf,
  sideOf,
  sides,
  stepsOf,
  sumSteps,
  typicalWait,
  verdictOf,
} from "../src/lib/health";
import { arcPath, arcsOf, buildTree, fold, inside, outward, pathOf, ringRadii } from "../src/lib/sunburst";
import { emptyUsage } from "../src/lib/usage";

const now = Date.parse("2026-12-17T12:00:00Z");
const mock = createMock(() => now);

function get<T>(path: string): T {
  const answer = mock({ method: "GET", url: new URL(path, "http://localhost"), cookies: {}, csrf: true, body: {} });
  expect(answer.status).toBe(200);
  return answer.body as T;
}

const row = (key: Record<string, string>, costMicros: number, requests = 1): UsageSummaryRow => ({
  key,
  costMicros,
  requests,
  errors: 0,
  upstreamErrors: 0,
  failovers: 0,
  durationMillis: 0,
  firstByteMillis: 0,
  usage: emptyUsage(),
});
const columns = ["client", "model", "upstream"];
const sum = (values: number[]) => values.reduce((total, value) => total + value, 0);

// One tool with nearly all of the money, and flows that are a hairline beside it.
const skewed = [
  row({ client: "claude-code", model: "claude-opus", upstream: "bedrock" }, 600_000),
  row({ client: "claude-code", model: "claude-sonnet", upstream: "bedrock" }, 380_000),
  row({ client: "claude-code", model: "claude-sonnet", upstream: "foundry" }, 15_000),
  row({ client: "codex", model: "gpt", upstream: "foundry" }, 4_000),
  row({ client: "curl", model: "gpt", upstream: "foundry" }, 40),
  row({ client: "curl", model: "claude-opus", upstream: "bedrock" }, 10),
];

test("the flow keeps every dollar, and no band is too thin to point at", () => {
  const flow = layoutFlow(skewed, columns, { height: 300, least: 3 });
  expect(flow.total).toBe(999_050);
  for (const column of flow.columns) expect(sum(column.map(({ value }) => value))).toBe(flow.total);
  for (const pair of [0, 1]) {
    expect(sum(flow.links.filter(({ from }) => from.column === pair).map(({ value }) => value))).toBe(flow.total);
  }
  expect(Math.min(...flow.links.map(({ height }) => height))).toBe(3);

  // To scale, a band that isn't floored is exactly its share of the height.
  const wide = flow.links.find(({ id }) => id === "0:claude-code>1:claude-opus");
  expect(wide?.floored).toBe(false);
  expect(wide?.height).toBeCloseTo((600_000 / flow.total) * 300, 6);
  const thin = flow.links.find(({ id }) => id === "0:curl>1:gpt");
  expect(thin).toMatchObject({ floored: true, height: 3, value: 40 });

  // Bands stay inside the names they belong to, and names don't overlap.
  for (const link of flow.links) {
    expect(link.fromTop).toBeGreaterThanOrEqual(link.from.top - 1e-9);
    expect(link.fromTop + link.height).toBeLessThanOrEqual(link.from.top + link.from.height + 1e-9);
    expect(link.toTop).toBeGreaterThanOrEqual(link.to.top - 1e-9);
    expect(link.toTop + link.height).toBeLessThanOrEqual(link.to.top + link.to.height + 1e-9);
  }
  for (const column of flow.columns) {
    for (let index = 1; index < column.length; index++) {
      expect(column[index].top).toBeGreaterThanOrEqual(column[index - 1].top + column[index - 1].height + 14 - 1e-9);
    }
  }
  expect(flow.height).toBeGreaterThanOrEqual(300);
  expect(layoutFlow([], columns, { height: 300 }).columns).toEqual([]);
});

test("the other scales enlarge small bands and keep their order", () => {
  const heights = (scale: "linear" | "sqrt" | "log") => {
    const flow = layoutFlow(skewed, columns, { height: 300, scale, least: 0 });
    const of = (id: string) => flow.links.find((link) => link.id === id)?.height ?? 0;
    return [of("0:claude-code>1:claude-opus"), of("0:codex>1:gpt"), of("0:curl>1:gpt")];
  };
  const [linear, root, log] = [heights("linear"), heights("sqrt"), heights("log")];
  for (const scale of [linear, root, log]) {
    expect(scale[0]).toBeGreaterThan(scale[1]);
    expect(scale[1]).toBeGreaterThan(scale[2]);
  }
  expect(linear[2]).toBeLessThan(0.1);
  // A hundredth of the money is a tenth of the height.
  expect(root[0] / root[1]).toBeCloseTo(Math.sqrt(600_000 / 4_000), 6);
  // Ten times the money adds the same height.
  expect(log[2]).toBeGreaterThan(20);
  expect(log[0] - log[1]).toBeCloseTo((Math.log10(600_000 / 4_000) * log[2]) / (1 + Math.log10(40 / 10)), 6);
});

test("the flow orders the outer names so that bands cross as little as possible", () => {
  // By money alone, `small` would stand below `large` and its band would cross both of large's.
  const rows = [
    row({ client: "large", model: "second", upstream: "x" }, 500),
    row({ client: "large", model: "third", upstream: "x" }, 300),
    row({ client: "small", model: "first", upstream: "y" }, 900),
    row({ client: "small", model: "first", upstream: "x" }, 50),
  ];
  const flow = layoutFlow(rows, columns, { height: 200 });
  expect(flow.columns[1].map(({ name }) => name)).toEqual(["first", "second", "third"]);
  expect(flow.columns[0].map(({ name }) => name)).toEqual(["small", "large"]);
  expect(flow.crossings).toBe(crossingsOf(flow.columns, flow.links));

  // No other order of the outer columns crosses less.
  const [first, middle, last] = flow.columns;
  for (const left of [first, [...first].reverse()]) {
    for (const right of [last, [...last].reverse()]) {
      expect(crossingsOf([left, middle, right], flow.links)).toBeGreaterThanOrEqual(flow.crossings - 1e-9);
    }
  }
});

test("small names fold into one that can be opened", () => {
  const rows = Array.from({ length: 12 }, (_, index) =>
    row({ client: "claude-code", model: `model-${index}`, upstream: "bedrock" }, 1_000 - index * 50),
  );
  const folded = layoutFlow(rows, columns, { height: 300, keep: 5 });
  const names = folded.columns[1];
  expect(names).toHaveLength(5);
  expect(names.at(-1)?.folded).toHaveLength(8);
  expect(sum(names.map(({ value }) => value))).toBe(folded.total);
  expect(folded.nodeOf(rows[11], 1)).toBe(names.at(-1));

  const open = layoutFlow(rows, columns, { height: 300, keep: 5, open: new Set([1]) });
  expect(open.columns[1]).toHaveLength(12);
  expect(open.columns[1].some(({ folded: group }) => group)).toBe(false);
});

test("pointing at a band follows its money through every column", () => {
  const flow = layoutFlow(skewed, columns, { height: 300 });
  const link = flow.links.find(({ id }) => id === "0:claude-code>1:claude-sonnet");
  if (!link) throw new Error("the band is missing");
  const trace = traceFlow(skewed, flow, { link });
  expect(trace.value).toBe(395_000);
  expect(trace.links.get(link.id)).toBe(1);
  // Sonnet's money splits between two providers, and other bands carry none of it.
  expect(trace.links.get("1:claude-sonnet>2:bedrock")).toBe(1);
  expect(trace.links.get("1:claude-sonnet>2:foundry")).toBe(1);
  expect(trace.links.has("0:codex>1:gpt")).toBe(false);
  expect(trace.nodes.get("2:foundry")).toBeCloseTo(15_000 / 19_040, 9);

  const node = flow.columns[2].find(({ name }) => name === "foundry");
  if (!node) throw new Error("the name is missing");
  const back = traceFlow(skewed, flow, { node });
  expect(back.value).toBe(19_040);
  expect(back.links.get("0:claude-code>1:claude-sonnet")).toBeCloseTo(15_000 / 395_000, 9);
  expect(back.rows.map(({ costMicros }) => costMicros)).toEqual([15_000, 4_000, 40]);
});

const pairs = [
  row({ user: "u1", userName: "Eva", model: "claude-opus-5-5" }, 500),
  row({ user: "u1", userName: "Eva", model: "gpt-6.2-sol" }, 100),
  row({ user: "u2", userName: "Max", model: "claude-opus-5-5" }, 300),
  ...Array.from({ length: 10 }, (_, index) => row({ user: `s${index}`, model: "claude-haiku-5-5" }, 10)),
];
const levels = [
  { kind: "person", plural: "people", key: (entry: UsageSummaryRow) => entry.key.user, property: "user" },
  { kind: "model", plural: "models", key: (entry: UsageSummaryRow) => entry.key.model, property: "model" },
];

test("the rings hold every dollar once per ring, and fold slices too narrow to point at", () => {
  const tree = buildTree(pairs, levels, "Everyone");
  expect(tree.value).toBe(1_000);
  expect(tree.children.map(({ key, value }) => [key, value]).slice(0, 2)).toEqual([
    ["u1", 600],
    ["u2", 300],
  ]);

  const arcs = arcsOf(tree, 2, 0.05);
  const first = arcs.filter(({ ring }) => ring === 1);
  expect(first.map(({ slice }) => slice.label)).toEqual(["u1", "u2", "10 smaller"]);
  expect(first[0].start).toBe(0);
  expect(first.at(-1)?.end).toBeCloseTo(1, 9);
  for (let index = 1; index < first.length; index++) expect(first[index].start).toBeCloseTo(first[index - 1].end, 9);

  // Each outer arc lies within the arc it belongs to, and together they fill it.
  const second = arcs.filter(({ ring }) => ring === 2);
  for (const parent of first) {
    const own = second.filter((arc) => arc.parent === parent);
    expect(sum(own.map(({ slice }) => slice.value))).toBe(parent.slice.value);
    expect(own[0].start).toBeCloseTo(parent.start, 9);
    expect(own.at(-1)?.end).toBeCloseTo(parent.end, 9);
  }

  // The group says what its members spent together, and opens into them.
  const group = first[2].slice;
  expect(outward(group).map(({ key, value }) => [key, value])).toEqual([["claude-haiku-5-5", 100]]);
  expect(inside(group)).toHaveLength(10);
  expect(pathOf(inside(group)[0]).map(({ key }) => key)).toEqual(["s0"]);
  expect(pathOf(second[0].slice).map(({ key }) => key)).toEqual(["u1", "claude-opus-5-5"]);

  // One small slice alone isn't worth a group.
  expect(fold(tree, tree.children.slice(0, 3), (slice) => slice.value / 1_000, 0.05)).toHaveLength(3);
});

test("what the gateway added up is one striped slice that keeps its place and its parts", () => {
  const rows = [
    row({ user: "u1", userName: "Eva", model: "claude-opus-5-5" }, 300),
    row({ user: "u2", userName: "Max", model: "claude-opus-5-5" }, 100),
    row({ user: "", model: "claude-opus-5-5" }, 400),
    row({ user: "", model: "gpt-6.2-sol" }, 200),
  ];
  const tree = buildTree(rows, levels, "Everyone", { property: "user", count: 2_975 });
  expect(tree.value).toBe(1_000);
  // The rest is the largest and still comes last.
  expect(tree.children.map(({ key, value, rest, stands }) => [key, value, rest, stands])).toEqual([
    ["u1", 300, undefined, undefined],
    ["u2", 100, undefined, undefined],
    ["", 600, true, 2_975],
  ]);
  const others = tree.children[2];
  expect(others.label).toBe("other people");
  expect(others.children.map(({ key, value }) => [key, value])).toEqual([
    ["claude-opus-5-5", 400],
    ["gpt-6.2-sol", 200],
  ]);

  // It never joins the group of small slices, and the arcs still fill the turn.
  const small = [
    ...rows,
    ...Array.from({ length: 4 }, (_, index) => row({ user: `s${index}`, model: "gpt-6.2-sol" }, 5)),
  ];
  const arcs = arcsOf(buildTree(small, levels, "Everyone", { property: "user", count: 9 }), 2, 0.05);
  const first = arcs.filter(({ ring }) => ring === 1);
  expect(first.map(({ slice }) => [slice.label, Boolean(slice.members), Boolean(slice.rest)])).toEqual([
    ["u1", false, false],
    ["u2", false, false],
    ["4 smaller", true, false],
    ["other people", false, true],
  ]);
  expect(first.at(-1)?.end).toBeCloseTo(1, 9);
  const outer = arcs.filter((arc) => arc.parent === first[3]);
  expect(sum(outer.map(({ slice }) => slice.value))).toBe(600);

  // With models inside, the people outside: the rest lies under each model, and nobody knows how many it is there.
  const reversed = buildTree(rows, [levels[1], levels[0]], "Everyone", { property: "user", count: 2_975 });
  const opus = reversed.children.find(({ key }) => key === "claude-opus-5-5");
  expect(opus?.children.map(({ key, rest, stands }) => [key, rest, stands])).toEqual([
    ["u1", undefined, undefined],
    ["u2", undefined, undefined],
    ["", true, undefined],
  ]);
  // Without a rest, an empty key is just an unknown name.
  expect(buildTree(rows, levels, "Everyone").children.some(({ rest }) => rest)).toBe(false);
});

test("the summary names the largest and adds up the others", () => {
  const all = get<UsageSummary>("/api/v1/usage/summary?groupBy=user,model");
  const cut = get<UsageSummary>("/api/v1/usage/summary?groupBy=user,model&top=5");
  const people = new Set(all.items.map(({ key }) => key.user));
  expect(new Set(cut.items.map(({ key }) => key.user)).size).toBe(6);
  expect(cut.others).toBe(people.size - 5);
  expect(sum(cut.items.map(({ costMicros }) => costMicros))).toBe(sum(all.items.map(({ costMicros }) => costMicros)));
  const tree = buildTree(cut.items, levels, "Everyone", { property: "user", count: cut.others });
  expect(tree.children.at(-1)).toMatchObject({ rest: true, stands: people.size - 5 });
});

test("rings have equal areas, and a whole turn can be drawn", () => {
  const radii = ringRadii(30, 150, 3);
  expect(radii[0]).toBe(30);
  expect(radii[3]).toBeCloseTo(150, 9);
  const areas = [1, 2, 3].map((ring) => radii[ring] ** 2 - radii[ring - 1] ** 2);
  expect(areas[1]).toBeCloseTo(areas[0], 6);
  expect(areas[2]).toBeCloseTo(areas[0], 6);
  expect(arcPath(10, 20, 0, 0.25)).toBe("M0.00,-20.00A20,20 0 0 1 20.00,-0.00L10.00,-0.00A10,10 0 0 0 0.00,-10.00Z");
  expect(arcPath(10, 20, 0, 1).match(/M/g)).toHaveLength(2);
});

test("a failure is put on the side that has to act", () => {
  expect(sideOf(200)).toBeUndefined();
  expect(sideOf(429, "budget")).toBe("rule");
  expect(sideOf(403, "refused_403")).toBe("rule");
  expect(sideOf(401, "refused_401")).toBe("request");
  expect(sideOf(404, "refused_404")).toBe("request");
  expect(sideOf(400, "refused_400")).toBe("request");
  expect(sideOf(500, "refused_500")).toBe("gateway");
  // A provider's own answer is passed on. Whose side it is depends on what it says.
  expect(sideOf(400, "upstream_400")).toBe("request");
  expect(sideOf(413, "upstream_413")).toBe("request");
  expect(sideOf(429, "upstream_429")).toBe("provider");
  expect(sideOf(529, "upstream_529")).toBe("provider");
  expect(sideOf(403, "upstream_403")).toBe("gateway");
  expect(sideOf(408, "upstream_408")).toBe("provider");
  expect(sideOf(422, "upstream_422")).toBe("request");
  expect(sideOf(502, "upstream_auth")).toBe("gateway");
  expect(sideOf(504, "upstream_timeout")).toBe("provider");
  expect(sideOf(502, "upstream_server_error")).toBe("provider");
  expect(sideOf(502, "upstream_stream_broke_off")).toBe("provider");
  expect(sideOf(502, "upstream_stream_overloaded_error")).toBe("provider");
  // Without a code, the status decides.
  expect(sideOf(503)).toBe("gateway");
  expect(sideOf(429)).toBe("rule");
  expect(sideOf(422)).toBe("request");

  expect(kindOf("budget")).toBeUndefined();
  expect(kindOf("upstream_stream_broke_off")).toBe("stream");
  expect(kindOf("upstream_529")).toBe("rate_limit");
  expect(kindOf("upstream_timeout")).toBe("timeout");
  expect(kindOf("upstream_500")).toBe("server_error");
});

test("the health report of the mock adds up with its requests", () => {
  const from = new Date(now - 86_400_000).toISOString();
  const to = new Date(now).toISOString();
  const report = get<HealthReport>(`/api/v1/health?from=${from}&to=${to}&stepSeconds=1800`);
  const events = get<UsageEventList>(
    `/api/v1/usage/events?limit=1000&q=${encodeURIComponent(`error && ${during(from, to)}`)}`,
  ).items as UsageEvent[];
  const summary = get<UsageSummary>(`/api/v1/usage/summary?groupBy=day&from=${from}&to=${to}`);

  const steps = stepsOf(report);
  expect(steps).toHaveLength(48);
  const all = sumSteps(steps);
  expect(all.requests).toBe(sum(summary.items.map(({ requests }) => requests)));
  expect(failedOf(all)).toBe(sum(summary.items.map(({ errors }) => errors)));
  for (const side of sides) expect(all.failed[side]).toBe(events.filter((event) => event.side === side).length);
  expect(all.failed.provider).toBeGreaterThan(0);

  // A provider's rows are its own, and every row together is the sum.
  const names = [...new Set(report.buckets.map(({ upstream }) => upstream))];
  expect(sum(names.map((name) => sumSteps(stepsOf(report, name)).requests))).toBe(all.requests);
  const bedrock = sumSteps(stepsOf(report, "bedrock"));
  expect(bedrock.failedAttempts).toBeGreaterThan(0);
  expect(bedrock.rescued).toBeLessThanOrEqual(bedrock.failedAttempts);
  expect(typicalWait(stepsOf(report, "bedrock"))?.median).toBeGreaterThan(0);
  expect(typicalWait(stepsOf(report, "nobody"))).toBeUndefined();

  // The staged outage: bedrock didn't answer, and the breaker took Claude out there.
  const verdict = verdictOf(report);
  expect(verdict.requests).toBe(all.requests);
  expect(verdict.worst?.upstream).toBe("bedrock");
  expect(report.breaks.filter(({ closedAt }) => !closedAt).map(({ model }) => model)).toEqual([
    "claude-opus-5-5",
    "gpt-6-luna",
  ]);
  const closed = report.breaks.filter(({ closedAt }) => closedAt);
  expect(closed).toHaveLength(3);
  expect(closed[0]).toMatchObject({ upstream: "bedrock", kind: "timeout" });
  expect(
    report.failovers.some(({ from: first, to: second }) => first === "bedrock" && second === "foundry-claude"),
  ).toBe(true);
  expect(sum(report.failovers.map(({ requests }) => requests))).toBeGreaterThan(0);

  // The links of the page find the same requests.
  const tried = get<UsageEventList>(
    `/api/v1/usage/events?limit=1000&q=${encodeURIComponent(`"bedrock" in tried && (attempts > 1 || error) && ${during(from, to)}`)}`,
  ).items as UsageEvent[];
  expect(tried.length).toBeGreaterThan(0);
  for (const event of tried) expect(event.tried?.some(({ upstream }) => upstream === "bedrock")).toBe(true);
  const onSide = get<UsageEventList>(`/api/v1/usage/events?q=${encodeURIComponent('side == "rule"')}`).items;
  expect(onSide.length).toBeGreaterThan(0);
  for (const event of onSide as UsageEvent[]) expect(sideOf(event.status, event.error)).toBe("rule");
});

test("a refused request leaves a count and no event", () => {
  const from = new Date(now - 7 * 86_400_000).toISOString();
  const to = new Date(now).toISOString();
  const report = get<HealthReport>(`/api/v1/health?from=${from}&to=${to}&stepSeconds=10800`);
  const all = sumSteps(stepsOf(report));
  const verdict = verdictOf(report);

  // The codes add up to the buckets, and the buckets are the ones without a provider.
  expect(verdict.refused).toBeGreaterThan(0);
  expect(verdict.refused).toBe(refusedOf(all));
  expect(sum(report.refusals.map(({ count }) => count))).toBe(verdict.refused);
  expect(report.refusals[0].code).toBe("budget_exhausted");
  for (const side of sides) {
    expect(all.refused[side]).toBe(
      sum(report.refusals.filter((entry) => entry.side === side).map(({ count }) => count)),
    );
  }
  expect(all.refused.provider).toBe(0);
  expect(report.buckets.filter(({ upstream }) => upstream).every(({ refused }) => refusedOf({ refused }) === 0)).toBe(
    true,
  );
  expect(sumSteps(stepsOf(report, "bedrock")).refused).toEqual({ gateway: 0, provider: 0, rule: 0, request: 0 });

  // They are no part of the requests, and a search finds none of them.
  const summary = get<UsageSummary>(`/api/v1/usage/summary?groupBy=day&from=${from}&to=${to}`);
  expect(all.requests).toBe(sum(summary.items.map(({ requests }) => requests)));
  const events = get<UsageEventList>(
    `/api/v1/usage/events?limit=1000&q=${encodeURIComponent(`error && ${during(from, to)}`)}`,
  );
  const codes = new Set(events.items.map(({ error }) => error));
  for (const code of ["budget", "refused_404", "budget_exhausted", "unknown_model"])
    expect(codes.has(code)).toBe(false);

  expect(refusalReason("budget_exhausted")).toBe("a budget was used up");
  expect(refusalReason("something_new")).toBe("of “something_new”");
  // A gateway from before refusals were counted reports none, and nothing breaks.
  const older = { ...report, refusals: undefined, buckets: report.buckets.map(({ refused: _, ...bucket }) => bucket) };
  expect(verdictOf(older as unknown as HealthReport)).toMatchObject({ refused: 0, refusals: [] });
});

test("the summary says which failures a provider caused, and IDs are UUIDs of version 7", () => {
  const rows = get<UsageSummary>("/api/v1/usage/summary?groupBy=upstream").items;
  const events = get<UsageEventList>("/api/v1/usage/events?limit=1000&q=error").items;
  for (const item of rows) {
    expect(item.upstreamErrors).toBeLessThanOrEqual(item.errors);
    expect(item.failovers).toBeLessThanOrEqual(item.requests);
  }
  expect(sum(rows.map(({ upstreamErrors }) => upstreamErrors))).toBeGreaterThan(0);
  expect(sum(rows.map(({ failovers }) => failovers))).toBeGreaterThan(0);
  // A request that never reached a provider is nobody's upstream failure.
  expect(rows.find(({ key }) => key.upstream === "")?.upstreamErrors ?? 0).toBe(0);

  const [event] = events;
  expect(event.requestId).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  expect(Number.parseInt(event.requestId.replaceAll("-", "").slice(0, 12), 16)).toBe(Date.parse(event.startedAt));
  const found = (filter: string) => get<UsageEventList>(`/api/v1/usage/events?q=${encodeURIComponent(filter)}`).items;
  expect(found(`request == "${event.requestId.toUpperCase()}"`)).toHaveLength(1);
  expect(found('request == "not-an-id"')).toHaveLength(0);
  // `user ==` and `session ==` are exact, while `contains` still ignores case.
  expect(found(`user == "${event.user}"`).length).toBeGreaterThan(0);
  expect(found(`user == "${event.user.toUpperCase()}"`)).toHaveLength(0);
  expect(found(`user contains "${event.user.toUpperCase()}"`).length).toBeGreaterThan(0);
});

test("one tool carries nearly all of the mock's spend, so that the hard cases show", () => {
  const { items } = get<UsageSummary>("/api/v1/usage/summary?groupBy=client,model,upstream");
  const flow = layoutFlow(items, columns, { height: 300, least: 3 });
  const tools = flow.columns[0];
  expect(Math.max(...tools.map(({ value }) => value)) / flow.total).toBeGreaterThan(0.9);
  expect(flow.links.some(({ floored }) => floored)).toBe(true);
});

test("the mock serves what the gateway added: totals, names, a contact and the start of a window", () => {
  const first = get<SessionList>("/api/v1/sessions");
  expect(first.nextPage).toBeDefined();
  expect(first.total?.sessions).toBeGreaterThan(first.items.length);
  expect(first.total?.requests).toBeGreaterThan(sum(first.items.map(({ requests }) => requests)));
  // Later pages come without it, so the page keeps the one of the first.
  expect(get<SessionList>(`/api/v1/sessions?page=${first.nextPage}`).total).toBeUndefined();

  const audit = get<AuditList>("/api/v1/audit");
  expect(audit.items.some(({ actorName }) => actorName)).toBe(true);
  expect(audit.items.some(({ action, targetName }) => action === "grant.create" && targetName)).toBe(true);
  // A shadow run has no person as its target.
  expect(audit.items.find(({ action }) => action === "shadow.start")?.targetName).toBeUndefined();

  expect(get<Me>("/api/v1/me").support).toEqual({
    name: "the platform team",
    url: "https://chat.example.com/ai-gateway",
  });
  expect(get<Me>("/api/v1/me?mock_support=0").support).toBeUndefined();

  const weekly = get<BudgetList>("/api/v1/budgets/me").items.find(({ name }) => name === "weekly");
  expect(Date.parse(weekly?.startedAt ?? "")).toBeLessThan(now);
  expect(Date.parse(weekly?.resetsAt ?? "") - Date.parse(weekly?.startedAt ?? "")).toBe(7 * 86_400_000);
});

test("a tag finds the requests that carry it and no others", () => {
  const all = get<UsageEventList>("/api/v1/usage/events?limit=1000").items;
  const page = (q: string) => get<UsageEventList>(`/api/v1/usage/events?limit=1000&q=${encodeURIComponent(q)}`).items;
  const tagged = page('"ci" in tags');
  expect(tagged.length).toBeGreaterThan(0);
  expect(tagged.every(({ client, tags }) => client === "python-sdk" && tags?.includes("ci"))).toBe(true);
  // Every request of that program in the same list is among them, and no other one.
  const ids = new Set(tagged.map(({ requestId }) => requestId));
  for (const event of all) expect(ids.has(event.requestId)).toBe(event.client === "python-sdk");
  expect(page('"nightly" in tags')).toHaveLength(0);
  expect(page('client == "python-sdk"').length).toBe(page('client == "python-sdk" && "ci" in tags').length);
});

test("every provider says whether it is a test provider", () => {
  const real = get<UpstreamList>("/api/v1/upstreams").items;
  expect(real.length).toBeGreaterThan(0);
  expect(real.every(({ mock: fake }) => fake === false)).toBe(true);
  const staged = mock({
    method: "GET",
    url: new URL("http://gateway.test/api/v1/upstreams"),
    cookies: { mock_fake: "1" },
    csrf: false,
    body: {},
  }).body as UpstreamList;
  expect(staged.items.filter(({ mock: fake }) => fake).map(({ name }) => name)).toEqual(["foundry-decision"]);
});
