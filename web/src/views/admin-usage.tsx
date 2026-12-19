"use client";

import { Download } from "lucide-react";
import { FilterBar, filterProblem } from "@/components/filter-bar";
import { Flow } from "@/components/flow";
import { Segmented } from "@/components/segmented";
import { RangePicker, SpendOverTime } from "@/components/spend";
import { Empty, PageHeader, Result, Section, Toolbar } from "@/components/states";
import { UsageStats } from "@/components/stats";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { UsageTable } from "@/components/usage-table";
import { ModelName, ShortId } from "@/components/values";
import { withParams } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { UsageSummary } from "@/lib/api/types.gen";
import { download, toCsv } from "@/lib/csv";
import { both, equals, since } from "@/lib/filter/language";
import { backgroundClass, modelLine } from "@/lib/model-lines";
import { searchHref, userHref } from "@/lib/navigation";
import { earlier, rangeOf, useUrlState } from "@/lib/url-state";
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
  const before = earlier(range);
  const path = (groupBy: string, from = range.from, to = range.to) =>
    withParams("/api/v1/usage/summary", { q: query, groupBy, from, to });

  const daily = useApi<UsageSummary>(path("day,model"));
  const grouped = useApi<UsageSummary>(path(dimension));
  const people = useApi<UsageSummary>(path("user"));
  const previous = useApi<UsageSummary>(path("day", before.from, before.to));
  const flow = useApi<UsageSummary>(path("client,model,upstream"));
  const problem = filterProblem(daily.error);

  return (
    <>
      <PageHeader title="Usage" description="What everyone spent, and where it went.">
        <RangePicker value={rangeValue} onChange={setRange} />
      </PageHeader>
      <Toolbar>
        <FilterBar
          value={query}
          onChange={setQuery}
          problem={problem}
          placeholder="&quot;engineering&quot; in groups && model contains &quot;opus&quot;"
        />
      </Toolbar>
      {!problem && (
        <>
          <Result from={daily} rows={8}>
            {(summary) =>
              summary.items.length ? (
                <>
                  <UsageStats
                    rows={summary.items}
                    before={previous.data?.items}
                    days={range.days}
                    people={people.data?.items.length}
                  />
                  <SpendOverTime summary={summary} />
                  <Section
                    title="Where the money went"
                    description="From the programs people use, through the models, to the providers that ran them."
                  >
                    <Result from={flow} rows={6}>
                      {({ items }) => <Flow rows={items} />}
                    </Result>
                  </Section>
                </>
              ) : (
                <Empty title="Nothing used in this time">Loosen the filter or choose a longer range.</Empty>
              )
            }
          </Result>
          <Section
            title="Breakdown"
            description="The most expensive first. Open a row to see what is behind it."
            aside={
              <div className="flex flex-wrap items-center justify-end gap-2">
                <Segmented label="Split by" value={dimension} options={dimensions} onChange={setBy} />
                <Button
                  variant="outline"
                  size="sm"
                  disabled={!grouped.data?.items.length}
                  onClick={() => grouped.data && exportSummary(grouped.data)}
                >
                  <Download aria-hidden />
                  CSV
                </Button>
              </div>
            }
            flush
          >
            <Result from={grouped} rows={8}>
              {(summary) => <Split summary={summary} query={query} since={range.from.slice(0, 10)} />}
            </Result>
          </Section>
        </>
      )}
    </>
  );
}

/** Saves the breakdown as it is shown, with every row and whole numbers of micro-dollars turned into dollars. */
function exportSummary(summary: UsageSummary) {
  const dimension = summary.groupBy[0];
  const header = [
    dimension,
    ...(dimension === "user" ? ["name"] : []),
    "cost_usd",
    "requests",
    "errors",
    "input_tokens",
    "output_tokens",
    "cache_read_tokens",
    "cache_write_tokens",
  ];
  const rows = summary.items.map(({ key, costMicros, requests, errors, usage }) => [
    key[dimension],
    ...(dimension === "user" ? [key.userName] : []),
    (costMicros / 1_000_000).toFixed(6),
    requests,
    errors,
    usage.input,
    usage.output,
    usage.cacheRead,
    usage.cacheWrite + usage.cacheWrite1h,
  ]);
  download(`usage-by-${dimension}-${summary.from.slice(0, 10)}-to-${summary.to.slice(0, 10)}.csv`, toCsv(header, rows));
  toast(`Saved ${rows.length} rows`);
}

function Split({ summary, query, since: day }: { summary: UsageSummary; query: string; since: string }) {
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
          if (!key) return <span className="text-muted-foreground">unknown</span>;
          if (dimension === "model") return <ModelName model={key} />;
          if (dimension !== "user") return key;
          const name = names.get(key);
          return name ? <span title={key}>{name}</span> : <ShortId id={key} />;
        }}
        href={({ key }) =>
          dimension === "user"
            ? userHref(key)
            : searchHref(both(query, since(day), equals(dimension === "group" ? "groups" : dimension, key)), "all")
        }
        barClass={({ key }) => (dimension === "model" ? backgroundClass[modelLine(key).slot] : "bg-primary/70")}
      />
      {totals.length > longestList && (
        <p className="border-t px-4 py-3 text-muted-foreground">
          The {longestList} most expensive of {totals.length}. Use a filter to see others.
        </p>
      )}
      {dimension === "group" && totals.length > 0 && (
        <p className="border-t px-4 py-3 text-muted-foreground">People in several groups count in each of them.</p>
      )}
    </>
  );
}
