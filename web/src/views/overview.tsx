"use client";

import Link from "next/link";
import { Attention, notices } from "@/components/attention";
import { Budgets, budgetAnswer } from "@/components/budgets";
import { RangePicker, SpendOverTime } from "@/components/spend";
import { Empty, PageHeader, Result, Section } from "@/components/states";
import { SpendSentence } from "@/components/summary";
import { buttonVariants } from "@/components/ui/button";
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

  // The page is named after its answer: the most pressing thing about the person's money.
  const answer = budgets.data && budgetAnswer(budgets.data.items, now, recent.data ? pace : undefined);
  const others = notices(
    budgets.data?.items ?? [],
    models.data?.items ?? [],
    recent.data?.items ?? [],
    pace,
    now,
  ).filter(({ id }) => id !== `budget-${answer?.budget}`);

  return (
    <>
      <PageHeader title={answer?.title ?? "Overview"} lead={answer?.lead} />

      <Attention items={others} />

      <Result from={budgets} rows={3}>
        {({ items }) =>
          items.length > 0 && (
            <Section title="Your budgets" description="A budget is the most you can spend in a stretch of time.">
              <Budgets budgets={items} now={now} pace={recent.data ? pace : undefined} />
            </Section>
          )
        }
      </Result>

      <Result from={usage} rows={8}>
        {(summary) =>
          summary.items.length ? (
            <>
              <SpendOverTime title="What you spent" summary={summary}>
                <div className="flex flex-wrap items-start justify-between gap-x-8 gap-y-3">
                  <SpendSentence rows={summary.items} before={previous.data?.items} days={range.days} />
                  <RangePicker value={rangeValue} onChange={setRange} />
                </div>
              </SpendOverTime>
              <Section title="By model" description="Open a row to see the requests behind it.">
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
            <Section title="What you spent" aside={<RangePicker value={rangeValue} onChange={setRange} />}>
              <Empty
                title={range.days === 1 ? "Nothing yet today" : `Nothing in the last ${range.days} days`}
                action={
                  <Link href="/connect" className={buttonVariants()}>
                    Set up Claude Code or Codex
                  </Link>
                }
              >
                Choose a longer time, or send a request through the gateway. It shows up here a few seconds later.
              </Empty>
            </Section>
          )
        }
      </Result>
    </>
  );
}
