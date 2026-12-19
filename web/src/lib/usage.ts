import type { Usage, UsageSummaryRow } from "./api/types.gen.ts";

export function inputTokens(usage: Usage): number {
  return usage.input + usage.cacheRead + usage.cacheWrite + usage.cacheWrite1h;
}

export function totalTokens(usage: Usage): number {
  return inputTokens(usage) + usage.output;
}

/** The share of the input that came from a cache, or undefined without input. */
export function cacheHitRate(usage: Usage): number | undefined {
  const total = inputTokens(usage);
  return total === 0 ? undefined : usage.cacheRead / total;
}

export interface Total {
  key: string;
  requests: number;
  errors: number;
  costMicros: number;
  usage: Usage;
}

export function emptyUsage(): Usage {
  return { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, cacheWrite1h: 0 };
}

/** Adds up rows that share a key, most expensive first. */
export function sumBy(rows: UsageSummaryRow[], keyOf: (row: UsageSummaryRow) => string): Total[] {
  const totals = new Map<string, Total>();
  for (const row of rows) {
    const key = keyOf(row);
    let total = totals.get(key);
    if (!total) {
      total = { key, requests: 0, errors: 0, costMicros: 0, usage: emptyUsage() };
      totals.set(key, total);
    }
    total.requests += row.requests;
    total.errors += row.errors;
    total.costMicros += row.costMicros;
    for (const field of Object.keys(total.usage) as (keyof Usage)[]) total.usage[field] += row.usage[field];
  }
  return [...totals.values()].sort((left, right) => right.costMicros - left.costMicros);
}

export function costOf(totals: Total[]): number {
  return totals.reduce((sum, total) => sum + total.costMicros, 0);
}

/** Every UTC day that overlaps the range, so that days without use show up. */
export function daysBetween(from: string, to: string): string[] {
  const days: string[] = [];
  const start = new Date(from);
  start.setUTCHours(0, 0, 0, 0);
  for (let time = start.getTime(); time < Date.parse(to); time += 86_400_000) {
    days.push(new Date(time).toISOString().slice(0, 10));
  }
  return days;
}
