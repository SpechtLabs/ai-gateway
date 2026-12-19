import { CircleAlert, TriangleAlert } from "lucide-react";
import { Meter } from "@/components/meter";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { Moment, Money } from "@/components/values";
import type { Budget } from "@/lib/api/types.gen";
import { forecast } from "@/lib/forecast";
import { duration, percent, shortMoney } from "@/lib/format";
import { cn } from "@/lib/utils";

/** From this share on, a budget asks for attention. */
const warnFrom = 0.8;

/** `pace` is what the person spends a day, in micro-dollars. With it, each budget says how long it lasts. */
export function Budgets({ budgets, now, pace }: { budgets: Budget[]; now: number; pace?: number }) {
  return (
    <ul className="grid gap-4 tabular-nums sm:grid-cols-2 xl:grid-cols-3">
      {budgets.map((budget) => (
        <BudgetCard key={budget.name} budget={budget} now={now} pace={pace} />
      ))}
    </ul>
  );
}

function BudgetCard({ budget, now, pace }: { budget: Budget; now: number; pace?: number }) {
  // A budget for some models only can't be judged by the spend on all of them.
  const ahead = pace !== undefined && !budget.models ? forecast(budget, pace, now) : undefined;
  const share = budget.limitMicros > 0 ? budget.spentMicros / budget.limitMicros : 1;
  const usedUp = !budget.unlimited && share >= 1;
  const close = !budget.unlimited && !usedUp && share >= warnFrom;

  return (
    <li>
      <Card className="h-full">
        <CardContent className="flex h-full flex-col gap-3">
          <div className="flex items-start justify-between gap-2">
            <div className="min-w-0">
              <p className="truncate font-medium">{budget.name}</p>
              <p className="text-xs text-muted-foreground">
                {budget.models ? `${budget.models} models` : "all models"}
              </p>
            </div>
            {usedUp && (
              <Badge variant="critical">
                <CircleAlert aria-hidden /> Used up
              </Badge>
            )}
            {close && (
              <Badge variant="warning">
                <TriangleAlert aria-hidden /> {percent(share)} used
              </Badge>
            )}
          </div>

          <p>
            <Money micros={budget.spentMicros} className="text-2xl font-semibold tracking-tight" />
            {!budget.unlimited && <span className="text-muted-foreground"> of {shortMoney(budget.limitMicros)}</span>}
            {budget.grantedMicros ? (
              <span className="block text-xs text-muted-foreground">
                with a {shortMoney(budget.grantedMicros)} grant
              </span>
            ) : null}
          </p>

          {budget.unlimited ? (
            <p className="text-muted-foreground">This budget doesn't limit you.</p>
          ) : (
            <Meter
              label={`${budget.name} budget`}
              text={`${percent(share)} used`}
              share={share}
              tone={usedUp ? "critical" : close ? "warning" : "calm"}
            />
          )}

          {ahead && (
            <p className={cn("text-xs", ahead.beforeReset ? "text-warning" : "text-muted-foreground")}>
              {ahead.beforeReset
                ? `At ${shortMoney(pace ?? 0)} a day it runs out in ${duration(ahead.runsOutAt - now)}, before it resets`
                : `At ${shortMoney(pace ?? 0)} a day it lasts until it resets`}
            </p>
          )}

          <p className="mt-auto text-xs text-muted-foreground">
            {budget.resetsAt ? (
              <>
                Resets <Moment time={budget.resetsAt} now={now} />, in {duration(Date.parse(budget.resetsAt) - now)}
              </>
            ) : (
              !budget.unlimited && "Starts with your next request"
            )}
          </p>
        </CardContent>
      </Card>
    </li>
  );
}
