"use client";

import { Budgets } from "@/components/budgets";
import { RangePicker, SpendOverTime } from "@/components/spend";
import { Empty, PageHeader, Result, Section } from "@/components/states";
import { UsageTable } from "@/components/usage-table";
import { ModelName } from "@/components/values";
import { withParams } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { BudgetList, UsageSummary } from "@/lib/api/types.gen";
import { backgroundClass, modelLine } from "@/lib/model-lines";
import { searchHref } from "@/lib/navigation";
import { withFilter } from "@/lib/query/grammar";
import { rangeOf, useUrlState } from "@/lib/url-state";
import { sumBy } from "@/lib/usage";
import { useNow } from "@/lib/use-now";

const budgetRefresh = 30_000;

export function OverviewView() {
  const now = useNow();
  const [rangeValue, setRange] = useUrlState("range", "30");
  const range = rangeOf(rangeValue, now);
  const budgets = useApi<BudgetList>("/api/v1/budgets/me", budgetRefresh);
  const usage = useApi<UsageSummary>(
    withParams("/api/v1/usage/summary", { scope: "me", groupBy: "day,model", from: range.from, to: range.to }),
  );

  return (
    <>
      <PageHeader title="Overview" />
      <Section title="Budgets">
        <Result from={budgets} rows={3}>
          {({ items }) =>
            items.length ? (
              <Budgets budgets={items} now={now} />
            ) : (
              <Empty title="No budget applies to you">Your requests aren't limited by cost.</Empty>
            )
          }
        </Result>
      </Section>

      <div className="mt-8 mb-3">
        <RangePicker value={rangeValue} onChange={setRange} />
      </div>
      <Result from={usage} rows={8}>
        {(summary) =>
          summary.items.length ? (
            <>
              <SpendOverTime summary={summary} />
              <Section title="By model">
                <UsageTable
                  label="Model"
                  totals={sumBy(summary.items, (row) => row.key.model)}
                  name={({ key }) => <ModelName model={key} />}
                  href={({ key }) => searchHref(withFilter(`model:${key}`, "after", range.from.slice(0, 10)))}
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
