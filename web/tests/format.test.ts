import { expect, test } from "vitest";
import { axisTicks, toDays } from "@/components/spend-chart";
import { compact, dayLabel, duration, moment, money, percent, shortMoney } from "@/lib/format";
import { modelLine } from "@/lib/model-lines";
import { cacheHitRate, daysBetween, emptyUsage, sumBy } from "@/lib/usage";

test.each([
  [0, "$0.00"],
  [1, "<$0.0001"],
  [1_234, "$0.0012"],
  [9_999, "$0.0100"],
  [10_000, "$0.01"],
  [1_005_000, "$1.01"],
  [999_999, "$1.00"],
  [1_234_567_890, "$1,234.57"],
])("money(%i) is %s", (micros, want) => expect(money(micros)).toBe(want));

test.each([
  [40_000_000, "$40"],
  [2_500_000, "$2.50"],
  [1_500_000_000, "$1,500"],
  [12_000_000_000, "$12K"],
])("shortMoney(%i) is %s", (micros, want) => expect(shortMoney(micros)).toBe(want));

test.each([
  [0, "0"],
  [999, "999"],
  [1_000, "1K"],
  [1_250, "1.3K"],
  [123_456, "123K"],
  [999_960, "1M"],
  [4_200_000, "4.2M"],
  [3_100_000_000, "3.1B"],
])("compact(%i) is %s", (value, want) => expect(compact(value)).toBe(want));

test.each([
  [0, "0%"],
  [0.001, "<1%"],
  [0.5, "50%"],
  [0.996, ">99%"],
  [1, "100%"],
  [1.003, "100%"],
])("percent(%f) is %s", (share, want) => expect(percent(share)).toBe(want));

test.each([
  [340, "340 ms"],
  [2_400, "2.4 s"],
  [59_960, "1m 00s"],
  [72_000, "1m 12s"],
  [3_599_800, "1h 00m"],
  [7_500_000, "2h 05m"],
  [273_600_000, "3d 4h"],
])("duration(%i) is %s", (millis, want) => expect(duration(millis)).toBe(want));

test("moment leaves out what is clear", () => {
  const now = Date.parse("2026-12-17T12:00:00Z");
  expect(moment("2026-12-17T08:02:00Z", now)).toBe("09:02");
  expect(moment("2026-12-15T08:02:00Z", now)).toBe("Tue 09:02");
  expect(moment("2026-12-03T08:02:00Z", now)).toBe("3 Dec 09:02");
  expect(moment("2025-12-03T08:02:00Z", now)).toBe("3 Dec 2025");
});

test("days are UTC days and have no gaps", () => {
  expect(dayLabel("2026-12-01")).toBe("1 Dec");
  expect(daysBetween("2026-11-29T00:00:00Z", "2026-12-02T00:00:00Z")).toEqual([
    "2026-11-29",
    "2026-11-30",
    "2026-12-01",
  ]);
});

const row = (day: string, model: string, costMicros: number) => ({
  key: { day, model },
  requests: 1,
  errors: 0,
  upstreamErrors: 0,
  failovers: 0,
  costMicros,
  durationMillis: 0,
  firstByteMillis: 0,
  usage: { ...emptyUsage(), input: 1, cacheRead: 3 },
});

test("totals add up and come sorted", () => {
  const totals = sumBy([row("a", "x", 1), row("b", "y", 5), row("b", "x", 2)], ({ key }) => key.model);
  expect(totals.map(({ key, costMicros, requests }) => [key, costMicros, requests])).toEqual([
    ["y", 5, 1],
    ["x", 3, 2],
  ]);
  expect(cacheHitRate(totals[1].usage)).toBe(0.75);
  expect(cacheHitRate(emptyUsage())).toBeUndefined();
});

test("chart days stack by model line", () => {
  const [first, second] = toDays(
    [row("2026-12-01", "claude-opus-5-5", 2), row("2026-12-01", "claude-opus-4-8", 3)],
    ["2026-12-01", "2026-12-02"],
  );
  expect(first.total).toBe(5);
  expect([...first.costs]).toEqual([[1, 5]]);
  expect(second.total).toBe(0);
});

test.each([
  [0, [0]],
  [9_000_000, [0, 2_500_000, 5_000_000, 7_500_000, 10_000_000]],
  [100_000_000, [0, 25_000_000, 50_000_000, 75_000_000, 100_000_000]],
])("axisTicks(%i)", (highest, want) => expect(axisTicks(highest)).toEqual(want));

test.each([
  ["claude-opus-5-5", "opus"],
  ["gpt-6.2-sol", "gpt-sol"],
  ["gpt-6-luna", "gpt"],
  ["kimi-k3", "open"],
  ["something-new", "other"],
  ["", "other"],
])("modelLine(%s) is %s", (model, want) => expect(modelLine(model).id).toBe(want));
