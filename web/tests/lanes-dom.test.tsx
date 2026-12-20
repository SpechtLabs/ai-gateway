// @vitest-environment happy-dom
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { RequestTable } from "@/components/request-table";
import { Timeline } from "@/components/timeline";
import { lanes } from "@/lib/timeline";
import { codexSession, codexSessionWithoutAgents, generateData } from "../mock/data";

afterEach(cleanup);

const now = Date.parse("2026-12-20T12:00:00Z");
const data = generateData(now);
const eventsOf = (session: string) => data.events.filter((event) => event.session === session);

test("the mock's Codex session has two subagents, one below the worker, and a review", () => {
  const result = lanes(eventsOf(codexSession));
  expect(result.map(({ name, depth }) => [name, depth])).toEqual([
    [undefined, 0],
    ["/root/explorer", 1],
    ["/root/worker", 1],
    ["/root/worker/tests", 2],
    ["review", 1],
  ]);
  // No agent of this session had two requests open at once.
  expect(result.every(({ rows }) => rows.length === 1)).toBe(true);
});

test("lanes carry the names, and the tree stands in for the path", () => {
  render(<Timeline events={eventsOf(codexSession)} onSelect={() => {}} />);
  expect(screen.getByText("Main agent")).toBeTruthy();
  for (const name of ["explorer", "worker", "tests", "review"]) expect(screen.getByText(name)).toBeTruthy();
  expect(screen.getByText("tests").title).toMatch(/^\/root\/worker\/tests, /);
  expect(screen.queryByText("several at once")).toBeNull();
});

test("requests that overlap in the main lane are in rows and are called several at once", () => {
  const events = eventsOf(codexSessionWithoutAgents);
  expect(events.every(({ agent }) => agent === undefined)).toBe(true);
  const [main, ...others] = lanes(events);
  expect(others).toEqual([]);
  expect(main.rows.length).toBeGreaterThan(1);
  for (const row of main.rows) {
    for (const [index, event] of row.entries()) {
      if (index === 0) continue;
      const before = row[index - 1];
      expect(Date.parse(before.startedAt) + before.durationMillis).toBeLessThanOrEqual(Date.parse(event.startedAt));
    }
  }
  render(<Timeline events={events} onSelect={() => {}} />);
  expect(screen.getByText("several at once").title).toMatch(/didn't say whether a subagent/);
});

test("the request table names the agent, and falls back to the end of its ID", () => {
  const events = eventsOf(codexSession).map((event) =>
    event.agentName === "review" ? { ...event, agentName: undefined } : event,
  );
  render(<RequestTable events={events} now={now} inSession />);
  const table = screen.getByRole("table");
  expect(within(table).getAllByText("/root/worker/tests").length).toBe(3);
  const unnamed = within(table).getAllByText(/^Subagent [0-9a-f]{6}$/);
  expect(unnamed.length).toBe(2);
  expect(unnamed[0].title).toMatch(/^0198c2d4-/);
  expect(within(table).getAllByText("main").length).toBe(5);
});
