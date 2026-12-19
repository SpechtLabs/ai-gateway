"use client";

import { FilterBar } from "@/components/filter-bar";
import { Segmented } from "@/components/segmented";
import { RangePicker, SpendOverTime } from "@/components/spend";
import { Empty, PageHeader, Result } from "@/components/states";
import { UsageTable } from "@/components/usage-table";
import { ModelName, ShortId } from "@/components/values";
import { withParams } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { UsageSummary } from "@/lib/api/types.gen";
import { backgroundClass, modelLine } from "@/lib/model-lines";
import { searchHref, userHref } from "@/lib/navigation";
import { parseQuery, withFilter } from "@/lib/query/grammar";
import { rangeOf, useUrlState } from "@/lib/url-state";
import { costOf, sumBy } from "@/lib/usage";
import { useNow } from "@/lib/use-now";

const dimensions = [
  { value: "user", label: "User" },
  { value: "group", label: "Group" },
  { value: "model", label: "Model" },
  { value: "upstream", label: "Upstream" },
  { value: "client", label: "Client" },
] as const;

type Dimension = (typeof dimensions)[number]["value"];

/** More rows than this say little, and the filter finds the rest. */
const longestList = 100;

export function AdminUsageView() {
  const now = useNow();
  const [query, setQuery] = useUrlState("q");
  const [rangeValue, setRange] = useUrlState("range", "30");
  const [by, setBy] = useUrlState("by", "user");
  const dimension = dimensions.find(({ value }) => value === by)?.value ?? "user";
  const range = rangeOf(rangeValue, now);
  const valid = parseQuery(query).errors.length === 0;
  const path = (groupBy: string) =>
    valid ? withParams("/api/v1/usage/summary", { q: query, groupBy, from: range.from, to: range.to }) : null;

  const daily = useApi<UsageSummary>(path("day,model"));
  const grouped = useApi<UsageSummary>(path(dimension));

  return (
    <>
      <PageHeader title="Everyone's usage" />
      <div className="mb-4 flex flex-wrap items-start gap-2">
        <RangePicker value={rangeValue} onChange={setRange} />
        <FilterBar value={query} onChange={setQuery} placeholder="group:engineering model:opus" />
      </div>
      {valid && (
        <>
          <Result from={daily} rows={8}>
            {(summary) =>
              summary.items.length ? (
                <SpendOverTime summary={summary} />
              ) : (
                <Empty title="Nothing used in this time">Remove a filter or choose a longer range.</Empty>
              )
            }
          </Result>
          <section className="mt-8">
            <div className="mb-2 flex flex-wrap items-center gap-x-3 gap-y-1">
              <h2 className="font-semibold">Split by</h2>
              <Segmented label="Split by" value={dimension} options={dimensions} onChange={setBy} />
            </div>
            <Result from={grouped} rows={8}>
              {(summary) => <Split summary={summary} query={query} since={range.from.slice(0, 10)} />}
            </Result>
          </section>
        </>
      )}
    </>
  );
}

function Split({ summary, query, since }: { summary: UsageSummary; query: string; since: string }) {
  // The rows of the last answer stay until the new ones are here, so ask them what they are.
  const dimension = summary.groupBy[0] as Dimension;
  const label = dimensions.find(({ value }) => value === dimension)?.label ?? dimension;
  const names = new Map(summary.items.map(({ key }) => [key[dimension], key.userName]));
  const totals = sumBy(summary.items, (row) => row.key[dimension] ?? "");

  return (
    <>
      <UsageTable
        label={label}
        totals={totals.slice(0, longestList)}
        allMicros={costOf(totals)}
        name={({ key }) => {
          if (!key) return <span className="text-ink-soft">unknown</span>;
          if (dimension === "model") return <ModelName model={key} />;
          if (dimension !== "user") return key;
          const name = names.get(key);
          return name ? <span title={key}>{name}</span> : <ShortId id={key} />;
        }}
        href={({ key }) =>
          dimension === "user"
            ? userHref(key)
            : searchHref(withFilter(withFilter(query, "after", since), dimension, key), "all")
        }
        barClass={({ key }) => (dimension === "model" ? backgroundClass[modelLine(key).slot] : "bg-ink-fill")}
      />
      {totals.length > longestList && (
        <p className="py-3 text-ink-soft">
          The {longestList} most expensive of {totals.length}. Use a filter to see others.
        </p>
      )}
      {dimension === "group" && totals.length > 0 && (
        <p className="py-3 text-ink-soft">People in several groups count in each of them.</p>
      )}
    </>
  );
}
