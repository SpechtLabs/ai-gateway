import { CircleAlert, TriangleAlert } from "lucide-react";
import { Meter } from "@/components/meter";
import { Moment, Money } from "@/components/values";
import type { Budget } from "@/lib/api/types.gen";
import { duration, percent, shortMoney } from "@/lib/format";

/** From this share on, a budget asks for attention. */
const warnFrom = 0.8;

export function Budgets({ budgets, now }: { budgets: Budget[]; now: number }) {
  return (
    <ul className="divide-y divide-line border-y border-line tabular-nums">
      {budgets.map((budget) => (
        <BudgetRow key={budget.name} budget={budget} now={now} />
      ))}
    </ul>
  );
}

function BudgetRow({ budget, now }: { budget: Budget; now: number }) {
  const share = budget.limitMicros > 0 ? budget.spentMicros / budget.limitMicros : 1;
  const usedUp = !budget.unlimited && share >= 1;
  const close = !budget.unlimited && !usedUp && share >= warnFrom;

  return (
    <li className="grid grid-cols-[1fr_auto] items-center gap-x-6 gap-y-1 py-2.5 lg:grid-cols-[12rem_minmax(0,1fr)_13rem_12rem]">
      <div>
        <span className="font-semibold">{budget.name}</span>
        <span className="block text-small text-ink-soft">
          {budget.models ? `${budget.models} models` : "all models"}
        </span>
      </div>

      {budget.unlimited ? (
        <span className="text-ink-soft max-lg:order-last max-lg:col-span-2">This budget doesn't limit you.</span>
      ) : (
        <div className="max-lg:order-last max-lg:col-span-2">
          <Meter
            label={`${budget.name} budget`}
            text={`${percent(share)} used`}
            share={share}
            tone={usedUp ? "critical" : close ? "warning" : "calm"}
          />
        </div>
      )}

      <div className="text-right lg:text-left">
        <Money micros={budget.spentMicros} className="font-semibold" />
        {!budget.unlimited && <span className="text-ink-soft"> of {shortMoney(budget.limitMicros)}</span>}
        {budget.grantedMicros ? (
          <span className="block text-small text-ink-soft">with a {shortMoney(budget.grantedMicros)} grant</span>
        ) : null}
      </div>

      <div className="max-lg:col-span-2 max-lg:flex max-lg:gap-3">
        {usedUp && (
          <span className="flex items-center gap-1 text-critical">
            <CircleAlert aria-hidden className="size-3.5" /> Used up
          </span>
        )}
        {close && (
          <span className="flex items-center gap-1 text-warning">
            <TriangleAlert aria-hidden className="size-3.5" /> {percent(share)} used
          </span>
        )}
        {budget.resetsAt ? (
          <span className="block text-ink-soft">
            Resets <Moment time={budget.resetsAt} now={now} />, in {duration(Date.parse(budget.resetsAt) - now)}
          </span>
        ) : (
          !budget.unlimited && <span className="block text-ink-soft">Starts with your next request</span>
        )}
      </div>
    </li>
  );
}
