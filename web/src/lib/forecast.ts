import type { Budget, UsageSummaryRow } from "@/lib/api/types.gen";

const day = 86_400_000;

/** What a person spends a day, from the days that are over. Today would pull it down. */
export function dailyPace(rows: UsageSummaryRow[], now: number, days = 7): number {
  const today = new Date(now).toISOString().slice(0, 10);
  const from = new Date(now - days * day).toISOString().slice(0, 10);
  let total = 0;
  for (const row of rows) {
    if (row.key.day && row.key.day >= from && row.key.day < today) total += row.costMicros;
  }
  return total / days;
}

export interface Forecast {
  /** When the budget is used up at this pace. */
  runsOutAt: number;
  /** Whether that is before the budget starts again. */
  beforeReset: boolean;
}

/** Says when a budget runs out. Nothing when it can't: no limit, no pace, or already used up. */
export function forecast(budget: Budget, paceMicros: number, now: number): Forecast | undefined {
  if (budget.unlimited || budget.limitMicros <= 0 || paceMicros <= 0) return undefined;
  const left = budget.limitMicros - budget.spentMicros;
  if (left <= 0) return undefined;
  const runsOutAt = now + (left / paceMicros) * day;
  const resets = budget.resetsAt ? Date.parse(budget.resetsAt) : Number.POSITIVE_INFINITY;
  return { runsOutAt, beforeReset: runsOutAt < resets };
}
