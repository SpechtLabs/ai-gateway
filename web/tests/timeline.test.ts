import { expect, test } from "vitest";
import type { UsageEvent } from "@/lib/api/types.gen";
import { agentLabel, lanes, ownName, timeScale } from "@/lib/timeline";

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

function named(requestId: string, afterSeconds: number, agent: string, agentName?: string, agentParent?: string) {
  return { ...event(requestId, afterSeconds, 5, agent), agentName, agentParent };
}

test("a subagent is below the agent that started it, in the order of first requests", () => {
  const result = lanes([
    event("a", 0, 5),
    named("b", 10, "worker", "/root/worker"),
    named("c", 20, "explorer", "/root/explorer"),
    named("d", 30, "tests", "/root/worker/tests", "worker"),
    named("e", 40, "lint", undefined, "worker"),
    named("f", 50, "deep", "deep", "tests"),
    named("g", 60, "review", "review"),
  ]);
  expect(result.map(({ agent, depth }) => [agent, depth])).toEqual([
    ["", 0],
    ["worker", 1],
    ["tests", 2],
    ["deep", 3],
    ["lint", 2],
    ["explorer", 1],
    ["review", 1],
  ]);
  const deep = result[3];
  // The worker has the explorer after it, and `tests` has `lint` after it.
  expect(deep.rails).toEqual([true, true]);
  expect(deep.last).toBe(true);
  expect(result[4]).toMatchObject({ rails: [true], last: true });
  expect(result[6]).toMatchObject({ rails: [], last: true, name: "review" });
});

test("a parent the session has no request of, and two agents that name each other, count as started by the main agent", () => {
  const result = lanes([
    event("a", 0, 5),
    named("b", 10, "x", undefined, "gone"),
    named("c", 20, "y", undefined, "z"),
    named("d", 30, "z", undefined, "y"),
  ]);
  expect(result.map(({ agent, depth }) => [agent, depth])).toEqual([
    ["", 0],
    ["x", 1],
    ["y", 1],
    ["z", 1],
  ]);
});

test("a session whose every request belongs to a subagent has no empty main lane", () => {
  expect(lanes([named("a", 0, "x", "review")]).map(({ agent, depth }) => [agent, depth])).toEqual([["x", 1]]);
});

test("a subagent without a name is called by the end of its ID", () => {
  expect(agentLabel("0198c2d4-5b3e-791f-a04c-7d2ab6159e03")).toBe("Subagent 159e03");
  expect(agentLabel("a1b2c3")).toBe("Subagent a1b2c3");
  expect(agentLabel("0198c2d4-5b3e-791f-a04c-7d2ab6159e03", "review")).toBe("review");
});

test("a path name loses the agents above it in a lane", () => {
  expect(ownName("/root/worker/tests")).toBe("tests");
  expect(ownName("review")).toBe("review");
  expect(ownName("/")).toBe("/");
});
