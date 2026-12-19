import { expect, test } from "vitest";
import type { UsageEvent } from "@/lib/api/types.gen";
import { lanes, timeScale } from "@/lib/timeline";

const start = Date.parse("2026-12-01T10:00:00Z");

function event(requestId: string, afterSeconds: number, seconds: number, agent?: string): UsageEvent {
  return {
    requestId,
    agent,
    startedAt: new Date(start + afterSeconds * 1_000).toISOString(),
    durationMillis: seconds * 1_000,
    costMicros: 1,
  } as UsageEvent;
}

test("one request fills the scale", () => {
  const scale = timeScale([event("a", 0, 10)]);
  expect(scale.position(start)).toBe(0);
  expect(scale.position(start + 10_000)).toBeCloseTo(1);
  expect(scale.breaks).toEqual([]);
});

test("long pauses shrink, short ones stay to scale", () => {
  const scale = timeScale([event("a", 0, 10), event("b", 20, 10), event("c", 3_630, 30)]);
  expect(scale.breaks).toHaveLength(1);
  expect(scale.breaks[0].millis).toBe(3_600_000);
  expect(scale.position(start + 30_000)).toBeCloseTo(0.48);
  expect(scale.position(start + 3_630_000)).toBeCloseTo(0.52);
  expect(scale.position(start + 3_660_000)).toBeCloseTo(1);
});

test("many pauses leave room for the work", () => {
  const scale = timeScale(Array.from({ length: 101 }, (_, index) => event(String(index), index * 1_000, 10)));
  const pauses = scale.breaks.reduce((sum, { from, to }) => sum + to - from, 0);
  expect(pauses).toBeCloseTo(0.4);
});

test("a request without a duration doesn't break the scale", () => {
  expect(timeScale([event("a", 0, 0)]).position(start)).toBe(0);
});

test("subagents get lanes, and parallel requests get rows", () => {
  const result = lanes([event("a", 0, 10), event("b", 1, 10, "x"), event("c", 5, 10, "x"), event("d", 12, 5, "x")]);
  expect(result.map(({ agent, requests }) => [agent, requests])).toEqual([
    ["", 1],
    ["x", 3],
  ]);
  expect(result[1].rows.map((row) => row.map(({ requestId }) => requestId))).toEqual([["b", "d"], ["c"]]);
});
