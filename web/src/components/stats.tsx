import { ArrowDownRight, ArrowUpRight, Minus } from "lucide-react";
import type { ReactNode } from "react";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import type { UsageSummaryRow } from "@/lib/api/types.gen";
import { compact, count, money, percent } from "@/lib/format";
import { cacheHitRate, emptyUsage, totalTokens } from "@/lib/usage";

/** One number with what it means. */
export function Stat({
  label,
  value,
  hint,
  change,
}: {
  label: string;
  value: ReactNode;
  hint?: ReactNode;
  /** Compared with the time before, as a share. 0.1 is ten percent more. */
  change?: number;
}) {
  return (
    <Card size="sm">
      <CardContent className="flex flex-col gap-1">
        <div className="flex items-center justify-between gap-2">
          <p className="text-muted-foreground">{label}</p>
          {change !== undefined && Number.isFinite(change) && <Change share={change} />}
        </div>
        <p className="text-2xl font-semibold tracking-tight tabular-nums">{value}</p>
        {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
      </CardContent>
    </Card>
  );
}

function Change({ share }: { share: number }) {
  const flat = Math.abs(share) < 0.005;
  const Icon = flat ? Minus : share > 0 ? ArrowUpRight : ArrowDownRight;
  return (
    <Badge variant="outline" className="tabular-nums" title="Compared with the same length of time before">
      <Icon aria-hidden />
      {flat ? "0%" : `${share > 0 ? "+" : "-"}${percent(Math.abs(share))}`}
    </Badge>
  );
}

function add(rows: UsageSummaryRow[]) {
  const usage = emptyUsage();
  let requests = 0;
  let errors = 0;
  let costMicros = 0;
  for (const row of rows) {
    requests += row.requests;
    errors += row.errors;
    costMicros += row.costMicros;
    for (const field of Object.keys(usage) as (keyof typeof usage)[]) usage[field] += row.usage[field];
  }
  return { requests, errors, costMicros, usage };
}

/** The totals of a time, next to the totals of the time before it. */
export function UsageStats({
  rows,
  before,
  days,
  people,
}: {
  rows: UsageSummaryRow[];
  /** The rows of the same length of time before. Without them nothing is compared. */
  before?: UsageSummaryRow[];
  days: number;
  /** How many people the rows are about, when that is more than one. */
  people?: number;
}) {
  const now = add(rows);
  const then = before && add(before);
  const change = (current: number, earlier?: number) => (earlier ? current / earlier - 1 : undefined);
  const hits = cacheHitRate(now.usage);
  const errorRate = now.requests ? now.errors / now.requests : 0;
  const span = days === 1 ? "today" : `in ${days} days`;

  return (
    <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
      <Stat
        label="Spend"
        value={money(now.costMicros)}
        change={change(now.costMicros, then?.costMicros)}
        hint={
          people
            ? `${count(people)} ${people === 1 ? "person" : "people"}, ${money(now.costMicros / people)} each`
            : `${money(now.costMicros / days)} a day ${span}`
        }
      />
      <Stat
        label="Requests"
        value={count(now.requests)}
        change={change(now.requests, then?.requests)}
        hint={`${compact(totalTokens(now.usage))} tokens`}
      />
      <Stat
        label="Failed requests"
        value={percent(errorRate)}
        hint={`${count(now.errors)} of ${count(now.requests)} got an error`}
      />
      <Stat
        label="Cache hits"
        value={hits === undefined ? "none" : percent(hits)}
        hint={`${compact(now.usage.cacheRead)} input tokens came from a cache`}
      />
    </div>
  );
}
