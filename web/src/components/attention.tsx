import { CalendarClock, CircleAlert, type LucideIcon, TriangleAlert, Wallet } from "lucide-react";
import Link from "next/link";
import type { ReactNode } from "react";
import type { Budget, Model, UsageSummaryRow } from "@/lib/api/types.gen";
import { type Forecast, forecast } from "@/lib/forecast";
import { dayLabel, percent } from "@/lib/format";
import { availability } from "@/lib/models";
import { modelHref } from "@/lib/navigation";
import { cn } from "@/lib/utils";
import { scoped } from "./budgets";

const day = 86_400_000;
/** A model that retires later than this isn't news yet. */
const retiresWithinDays = 60;

export interface Notice {
  id: string;
  tone: "critical" | "warning";
  icon: LucideIcon;
  text: ReactNode;
}

/** What the person should know before it surprises them: budgets, and the models they use. */
export function notices(
  budgets: Budget[],
  models: Model[],
  used: UsageSummaryRow[],
  pace: number,
  now: number,
): Notice[] {
  const found: Notice[] = [];
  for (const budget of budgets) {
    if (budget.unlimited) continue;
    const share = budget.limitMicros > 0 ? budget.spentMicros / budget.limitMicros : 1;
    const ahead: Forecast | undefined = scoped(budget) ? undefined : forecast(budget, pace, now);
    if (share >= 1) {
      found.push({
        id: `budget-${budget.name}`,
        tone: "critical",
        icon: CircleAlert,
        text: `Your ${budget.name} budget is used up. Requests it covers are refused until it starts again.`,
      });
    } else if (ahead?.beforeReset) {
      found.push({
        id: `budget-${budget.name}`,
        tone: "warning",
        icon: Wallet,
        text: `At the pace of your last 7 days, your ${budget.name} budget runs out on ${dayLabel(new Date(ahead.runsOutAt).toISOString().slice(0, 10))}, before it starts again. It is ${percent(share)} used.`,
      });
    }
  }
  const mine = new Set(used.map(({ key }) => key.model));
  for (const model of models) {
    if (!mine.has(model.name) || !model.allowed) continue;
    const link = (
      <Link href={modelHref(model.name)} className="link font-bold">
        {model.displayName || model.name}
      </Link>
    );
    const state = availability(model, now);
    if (state === "down") {
      found.push({
        id: `down-${model.name}`,
        tone: "critical",
        icon: CircleAlert,
        text: <>{link} doesn't answer right now: every provider that runs it failed. The gateway keeps trying.</>,
      });
    } else if (state === "degraded") {
      found.push({
        id: `failover-${model.name}`,
        tone: "warning",
        icon: TriangleAlert,
        text: <>{link} runs at its second provider after errors at the first. Your requests still work.</>,
      });
    }
    if (model.retires && Date.parse(model.retires) - now < retiresWithinDays * day) {
      found.push({
        id: `retires-${model.name}`,
        tone: "warning",
        icon: CalendarClock,
        text: (
          <>
            {link} retires on {dayLabel(model.retires)}. Move what uses it to another model before then.
          </>
        ),
      });
    }
  }
  return found.sort((left, right) => Number(right.tone === "critical") - Number(left.tone === "critical"));
}

export function Attention({ items }: { items: Notice[] }) {
  if (!items.length) return null;
  return (
    <section aria-label="Worth knowing">
      <ul className="max-w-4xl space-y-2">
        {items.map(({ id, tone, icon: Icon, text }) => (
          <li key={id} className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3">
            <Icon
              aria-hidden
              className={cn("mt-[3px] size-4", tone === "critical" ? "text-critical" : "text-warning")}
            />
            <p className="text-pretty">{text}</p>
          </li>
        ))}
      </ul>
    </section>
  );
}
