import type { UsageEvent } from "./api/types.gen.ts";

/** Waiting longer than this is shown as a short break instead of to scale. */
const idleMillis = 90_000;

/** The width of a break, as a share of all the time that is drawn to scale. */
const breakShare = 0.04;

export interface Break {
  /** Positions between 0 and 1. */
  from: number;
  to: number;
  millis: number;
}

export interface TimeScale {
  position(time: number): number;
  breaks: Break[];
  /** The stretches that are to scale, for placing ticks. */
  spans: { start: number; end: number }[];
}

export function endOf(event: UsageEvent): number {
  return Date.parse(event.startedAt) + event.durationMillis;
}

/**
 * Maps times to positions. A session often pauses for longer than it works,
 * so on a plain scale its requests would be too thin to see.
 */
export function timeScale(events: UsageEvent[]): TimeScale {
  const spans: { start: number; end: number }[] = [];
  const sorted = [...events].sort((left, right) => Date.parse(left.startedAt) - Date.parse(right.startedAt));
  for (const event of sorted) {
    const start = Date.parse(event.startedAt);
    const end = Math.max(endOf(event), start + 1);
    const last = spans.at(-1);
    if (last && start - last.end <= idleMillis) last.end = Math.max(last.end, end);
    else spans.push({ start, end });
  }

  const active = spans.reduce((sum, span) => sum + span.end - span.start, 0);
  const pause = Math.min(breakShare, 0.4 / Math.max(1, spans.length - 1));
  const perMilli = (1 - pause * (spans.length - 1)) / active;

  const breaks: Break[] = [];
  const offsets: number[] = [];
  let offset = 0;
  for (const [index, span] of spans.entries()) {
    offsets.push(offset);
    offset += (span.end - span.start) * perMilli;
    const next = spans[index + 1];
    if (next) {
      breaks.push({ from: offset, to: offset + pause, millis: next.start - span.end });
      offset += pause;
    }
  }

  return {
    breaks,
    spans,
    position(time) {
      const index = spans.findLastIndex((span) => span.start <= time);
      if (index === -1) return 0;
      const span = spans[index];
      return offsets[index] + (Math.min(time, span.end) - span.start) * perMilli;
    },
  };
}

export interface Lane {
  /** Empty for the main agent. */
  agent: string;
  /** What the program calls the subagent, when it says so. */
  name?: string;
  /** How many agents are above this one. The main agent is at 0. */
  depth: number;
  /**
   * One entry per agent above this one, except the main agent: whether that
   * agent has another subagent further down, so its line passes this lane.
   */
  rails: boolean[];
  /** The last subagent its parent started. */
  last: boolean;
  /** Requests that ran at the same time are in different rows. */
  rows: UsageEvent[][];
  requests: number;
  costMicros: number;
}

/** A subagent's name, or "Subagent" with the end of its ID when the program gave none. */
export function agentLabel(agent: string, name?: string): string {
  return name || `Subagent ${shortAgent(agent)}`;
}

/**
 * The end of an agent's ID. The start of a thread ID is the time it was made,
 * which two subagents of one turn share.
 */
export function shortAgent(agent: string): string {
  return agent.length > 8 ? agent.slice(-6) : agent;
}

/** A name like `/root/worker/tests` without the agents above it, which the tree already shows. */
export function ownName(name: string): string {
  if (!name.startsWith("/")) return name;
  return name.slice(name.lastIndexOf("/") + 1) || name;
}

/**
 * One lane for the main agent, then every subagent below the agent that
 * started it. Subagents of one agent are in the order of their first request.
 * A parent the session has no request of counts as the main agent.
 */
export function lanes(events: UsageEvent[]): Lane[] {
  const byAgent = new Map<string, UsageEvent[]>([["", []]]);
  for (const event of events) {
    const agent = event.agent ?? "";
    const list = byAgent.get(agent);
    if (list) list.push(event);
    else byAgent.set(agent, [event]);
  }

  const children = new Map<string, string[]>();
  const sorted = [...byAgent.keys()]
    .filter((agent) => agent !== "")
    .sort((left, right) => firstStart(byAgent.get(left)) - firstStart(byAgent.get(right)));
  for (const agent of sorted) {
    const said = byAgent.get(agent)?.find(({ agentParent }) => agentParent)?.agentParent ?? "";
    const parent = said !== agent && byAgent.has(said) && !isBelow(said, agent, byAgent) ? said : "";
    children.set(parent, [...(children.get(parent) ?? []), agent]);
  }

  const result: Lane[] = [];
  const add = (agent: string, depth: number, rails: boolean[], last: boolean) => {
    const list = byAgent.get(agent) ?? [];
    if (list.length > 0) {
      result.push({
        agent,
        name: list.find(({ agentName }) => agentName)?.agentName,
        depth,
        rails,
        last,
        rows: packRows(list),
        requests: list.length,
        costMicros: list.reduce((sum, event) => sum + event.costMicros, 0),
      });
    }
    const below = children.get(agent) ?? [];
    for (const [index, child] of below.entries()) {
      add(child, depth + 1, depth === 0 ? [] : [...rails, !last], index === below.length - 1);
    }
  };
  add("", 0, [], true);
  return result;
}

function firstStart(events: UsageEvent[] = []): number {
  return Math.min(...events.map(({ startedAt }) => Date.parse(startedAt)));
}

/** Whether `agent` names `above` as one of the agents over it. Two agents that name each other would never end. */
function isBelow(agent: string, above: string, byAgent: Map<string, UsageEvent[]>): boolean {
  const seen = new Set<string>();
  let current = agent;
  while (current && !seen.has(current)) {
    if (current === above) return true;
    seen.add(current);
    current = byAgent.get(current)?.find(({ agentParent }) => agentParent)?.agentParent ?? "";
  }
  return false;
}

function packRows(events: UsageEvent[]): UsageEvent[][] {
  const rows: UsageEvent[][] = [];
  for (const event of events) {
    const free = rows.find((row) => endOf(row[row.length - 1]) <= Date.parse(event.startedAt));
    if (free) free.push(event);
    else rows.push([event]);
  }
  return rows;
}
