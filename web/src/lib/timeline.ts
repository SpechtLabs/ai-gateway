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
  /** Empty for the main conversation. */
  agent: string;
  /** Requests that ran at the same time are in different rows. */
  rows: UsageEvent[][];
  requests: number;
  costMicros: number;
}

/** One lane for the main conversation, then one per subagent as they appear. */
export function lanes(events: UsageEvent[]): Lane[] {
  const byAgent = new Map<string, UsageEvent[]>([["", []]]);
  for (const event of events) {
    const agent = event.agent ?? "";
    const list = byAgent.get(agent);
    if (list) list.push(event);
    else byAgent.set(agent, [event]);
  }

  return [...byAgent]
    .filter(([, list]) => list.length > 0)
    .map(([agent, list]) => ({
      agent,
      rows: packRows(list),
      requests: list.length,
      costMicros: list.reduce((sum, event) => sum + event.costMicros, 0),
    }));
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
