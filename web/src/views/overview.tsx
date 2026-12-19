"use client";

import { Wallet } from "lucide-react";
import { Attention, notices } from "@/components/attention";
import { Budgets } from "@/components/budgets";
import { RangePicker, SpendOverTime } from "@/components/spend";
import { Empty, PageHeader, Result, Section } from "@/components/states";
import { UsageStats } from "@/components/stats";
import { UsageTable } from "@/components/usage-table";
import { ModelName } from "@/components/values";
import { withParams } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { BudgetList, ModelList, UsageSummary } from "@/lib/api/types.gen";
import { both, equals, since } from "@/lib/filter/language";
import { dailyPace } from "@/lib/forecast";
import { backgroundClass, modelLine } from "@/lib/model-lines";
import { searchHref } from "@/lib/navigation";
import { earlier, rangeOf, useUrlState } from "@/lib/url-state";
import { sumBy } from "@/lib/usage";
import { useNow } from "@/lib/use-now";

const budgetRefresh = 30_000;

export function OverviewView() {
  const now = useNow();
  const [rangeValue, setRange] = useUrlState("range", "30");
  const range = rangeOf(rangeValue, now);
  const before = earlier(range);
  const budgets = useApi<BudgetList>("/api/v1/budgets/me", budgetRefresh);
  const usage = useApi<UsageSummary>(
    withParams("/api/v1/usage/summary", { scope: "me", groupBy: "day,model", from: range.from, to: range.to }),
  );
  const previous = useApi<UsageSummary>(
    withParams("/api/v1/usage/summary", { scope: "me", groupBy: "day", from: before.from, to: before.to }),
  );

  // The pace always comes from the last week, whatever range is shown.
  const week = rangeOf("7", now);
  const recent = useApi<UsageSummary>(
    withParams("/api/v1/usage/summary", { scope: "me", groupBy: "day,model", from: week.from, to: week.to }),
  );
  const models = useApi<ModelList>("/api/v1/models", budgetRefresh);
  const pace = dailyPace(recent.data?.items ?? [], now);

  return (
    <>
      <PageHeader title="Overview" description="Your budgets, and what you spent through the gateway.">
        <RangePicker value={rangeValue} onChange={setRange} />
      </PageHeader>

      <Attention
        items={notices(budgets.data?.items ?? [], models.data?.items ?? [], recent.data?.items ?? [], pace, now)}
      />

      <Result from={budgets} rows={3}>
        {({ items }) =>
          items.length ? (
            <Budgets budgets={items} now={now} pace={recent.data ? pace : undefined} />
          ) : (
            <Empty icon={Wallet} title="No budget applies to you">
              Your requests aren't limited by cost.
            </Empty>
          )
        }
      </Result>

      <Result from={usage} rows={8}>
        {(summary) =>
          summary.items.length ? (
            <>
              <UsageStats rows={summary.items} before={previous.data?.items} days={range.days} />
              <SpendOverTime summary={summary} />
              <Section title="By model" description="Open a row to see its requests." flush>
                <UsageTable
                  label="Model"
                  totals={sumBy(summary.items, (row) => row.key.model)}
                  name={({ key }) => <ModelName model={key} />}
                  href={({ key }) => searchHref(both(equals("model", key), since(range.from.slice(0, 10))))}
                  barClass={({ key }) => backgroundClass[modelLine(key).slot]}
                />
              </Section>
            </>
          ) : (
            <Empty title="Nothing used in this time">
              Choose a longer range, or send a request through the gateway. It shows up here a few seconds later.
            </Empty>
          )
        }
      </Result>
    </>
  );
}
