import { CircleAlert, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { Meter } from "@/components/meter";
import { Support } from "@/components/support";
import { Badge } from "@/components/ui/badge";
import { Moment, Money } from "@/components/values";
import type { Budget } from "@/lib/api/types.gen";
import { forecast } from "@/lib/forecast";
import { duration, money, percent, shortMoney } from "@/lib/format";

/** From this share on, a budget asks for attention. */
const warnFrom = 0.8;
const day = 86_400_000;

function shareOf(budget: Budget): number {
  return budget.limitMicros > 0 ? budget.spentMicros / budget.limitMicros : 1;
}

/** Whether the budget counts only some models. */
export function scoped(budget: Budget): boolean {
  return (budget.models?.length ?? 0) > 0;
}

function covers(budget: Budget): string {
  return scoped(budget) ? `models named ${budget.models?.join(", ")}` : "all models";
}

export interface BudgetAnswer {
  /** The budget the answer is about. */
  budget?: string;
  tone: "calm" | "warning" | "critical";
  title: string;
  lead: ReactNode;
}

/**
 * The one thing a person should know about their money, in a sentence: a
 * budget that is used up, one that won't last, or how much is left.
 */
export function budgetAnswer(budgets: Budget[], now: number, pace?: number): BudgetAnswer {
  const limited = budgets.filter((budget) => !budget.unlimited);
  if (limited.length === 0) {
    return {
      tone: "calm",
      title: "Nothing limits what you spend",
      lead: "No budget applies to you. What you use is still counted below.",
    };
  }
  const back = (budget: Budget) =>
    budget.resetsAt ? (
      <>
        It starts again <Moment time={budget.resetsAt} now={now} />, in {duration(Date.parse(budget.resetsAt) - now)}.
      </>
    ) : (
      "It starts again with the next window."
    );

  const usedUp = limited.find((budget) => shareOf(budget) >= 1);
  if (usedUp) {
    const rest = limited.length > 1 && scoped(usedUp) ? " Other models still work." : "";
    return {
      budget: usedUp.name,
      tone: "critical",
      title: `Your ${usedUp.name} budget is used up`,
      lead: (
        <>
          Until it starts again, the gateway refuses your requests to {covers(usedUp)}.{rest} {back(usedUp)} If you
          can't wait, ask <Support otherwise="an admin" /> for a grant.
        </>
      ),
    };
  }

  const short = limited.find(
    (budget) => !scoped(budget) && pace !== undefined && forecast(budget, pace, now)?.beforeReset,
  );
  if (short && pace !== undefined) {
    const runsOut = forecast(short, pace, now)?.runsOutAt ?? now;
    return {
      budget: short.name,
      tone: "warning",
      title: `Your ${short.name} budget runs out in ${duration(runsOut - now)} at this pace`,
      lead: (
        <>
          You spent {money(short.spentMicros)} of {shortMoney(short.limitMicros)}, and about {shortMoney(pace)} a day
          lately. {back(short)}
        </>
      ),
    };
  }

  // The tightest budget is the one that matters next.
  const tightest = limited.reduce((left, right) => (shareOf(right) > shareOf(left) ? right : left));
  return {
    budget: tightest.name,
    tone: "calm",
    title: `${money(tightest.limitMicros - tightest.spentMicros)} left in your ${tightest.name} budget`,
    lead: (
      <>
        You spent {money(tightest.spentMicros)} of {shortMoney(tightest.limitMicros)}. {back(tightest)}
      </>
    ),
  };
}

/** `pace` is what the person spends a day, in micro-dollars. With it, each budget says how long it lasts. */
export function Budgets({ budgets, now, pace }: { budgets: Budget[]; now: number; pace?: number }) {
  return (
    <ul className="tabular-nums">
      {budgets.map((budget) => (
        <BudgetRow key={budget.name} budget={budget} now={now} pace={pace} />
      ))}
    </ul>
  );
}

function BudgetRow({ budget, now, pace }: { budget: Budget; now: number; pace?: number }) {
  // A budget for some models only can't be judged by the spend on all of them.
  const ahead = pace !== undefined && !scoped(budget) ? forecast(budget, pace, now) : undefined;
  const share = shareOf(budget);
  const usedUp = !budget.unlimited && share >= 1;
  const close = !budget.unlimited && !usedUp && share >= warnFrom;
  const untilReset = budget.resetsAt ? Date.parse(budget.resetsAt) - now : 0;
  const coming = ahead && pace && budget.limitMicros > 0 ? ((untilReset / day) * pace) / budget.limitMicros : undefined;

  return (
    <li className="grid gap-x-8 gap-y-2 border-b py-4 first:pt-0 md:grid-cols-[minmax(9rem,14rem)_minmax(0,1fr)] xl:grid-cols-[14rem_13rem_minmax(0,1fr)_minmax(0,24rem)] xl:items-center">
      <div className="min-w-0">
        <p className="truncate text-lg leading-tight font-bold">{budget.name}</p>
        <p className="text-muted-foreground">{covers(budget)}</p>
      </div>

      <p>
        <Money micros={budget.spentMicros} className="text-lg font-bold" />
        {!budget.unlimited && <span className="text-muted-foreground"> of {shortMoney(budget.limitMicros)}</span>}
        {budget.grantedMicros ? (
          <span className="block text-muted-foreground">with a {shortMoney(budget.grantedMicros)} grant</span>
        ) : null}
      </p>

      {budget.unlimited ? (
        <p className="text-muted-foreground md:col-span-2">This budget doesn't limit you.</p>
      ) : (
        <>
          <Meter
            label={`${budget.name} budget`}
            text={`${percent(share)} used`}
            share={share}
            ahead={coming}
            tone={usedUp ? "critical" : close ? "warning" : "calm"}
            className="max-xl:order-last max-xl:md:col-span-2"
          />
          <p className="text-pretty">
            {usedUp && (
              <Badge variant="critical" className="mr-2">
                <CircleAlert aria-hidden /> Used up
              </Badge>
            )}
            {close && (
              <Badge variant="warning" className="mr-2">
                <TriangleAlert aria-hidden /> {percent(share)} used
              </Badge>
            )}
            {ahead && (
              <span className={ahead.beforeReset ? "font-semibold text-warning" : undefined}>
                {ahead.beforeReset
                  ? `At ${shortMoney(pace ?? 0)} a day it runs out in ${duration(ahead.runsOutAt - now)}, before it resets. `
                  : `At ${shortMoney(pace ?? 0)} a day it lasts until it resets. `}
              </span>
            )}
            <span className="text-muted-foreground">
              {budget.resetsAt ? (
                <>
                  {budget.startedAt && (
                    <>
                      Counts since <Moment time={budget.startedAt} now={now} />.{" "}
                    </>
                  )}
                  Resets <Moment time={budget.resetsAt} now={now} />, in {duration(untilReset)}
                </>
              ) : (
                "Starts with the next request"
              )}
            </span>
          </p>
        </>
      )}
    </li>
  );
}
