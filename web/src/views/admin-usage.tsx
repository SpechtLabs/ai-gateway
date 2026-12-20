"use client";

import { FilterBar, filterProblem } from "@/components/filter-bar";
import { MoneyFlow } from "@/components/flow";
import { Segmented } from "@/components/segmented";
import { RangePicker, SpendOverTime } from "@/components/spend";
import { Empty, PageHeader, Result, Section, Toolbar } from "@/components/states";
import { SpendSentence } from "@/components/summary";
import { SpendRings } from "@/components/sunburst";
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
  { value: "user", label: "Person" },
  { value: "group", label: "Group" },
  { value: "model", label: "Model" },
  { value: "upstream", label: "Provider" },
  { value: "client", label: "Used with" },
] as const;

type Dimension = (typeof dimensions)[number]["value"];

/** More rows than this say little, and the filter finds the rest. */
const longestList = 100;
const namedPeople = 25;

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
  // The rings name the people who spent most. The gateway adds up everyone else, so the answer stays small.
  const pairs = useApi<UsageSummary>(`${path("user,model")}&top=${namedPeople}`);
  // A band or a slice leads to the requests behind it, with the filter and the time of this page.
  const requestsOf = (conditions: { dimension: string; value: string }[]) =>
    searchHref(
      both(
        query,
        since(range.from.slice(0, 10)),
        ...conditions.map(({ dimension, value }) => equals(dimension, value)),
      ),
      "all",
    );
  const problem = filterProblem(daily.error);

  return (
    <>
      <PageHeader title="Spending" description="What everyone spent through the gateway, and on what.">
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
                  <SpendOverTime title="What everyone spent" summary={summary}>
                    <SpendSentence
                      rows={summary.items}
                      before={previous.data?.items}
                      days={range.days}
                      who="everyone"
                      people={people.data?.items.length}
                    />
                  </SpendOverTime>
                  <Result from={flow} rows={6}>
                    {({ items }) => <MoneyFlow rows={items} hrefFor={requestsOf} />}
                  </Result>
                  <Result from={pairs} rows={6}>
                    {({ items, others }) => <SpendRings rows={items} others={others} hrefFor={requestsOf} />}
                  </Result>
                </>
              ) : (
                <Empty title="Nobody spent anything in this time">Loosen the filter or choose a longer time.</Empty>
              )
            }
          </Result>
          {/* Without any spend the sentence above has said it, and an empty table adds nothing. */}
          {grouped.data?.items.length !== 0 && (
            <Section
              title="Who and what"
              description="The most expensive first. Open a row to see what is behind it."
              aside={
                <div className="flex flex-wrap items-center justify-end gap-2 max-sm:justify-start">
                  <Segmented label="Split by" value={dimension} options={dimensions} onChange={setBy} />
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={!grouped.data?.items.length}
                    onClick={() => grouped.data && exportSummary(grouped.data)}
                  >
                    Save as CSV
                  </Button>
                </div>
              }
            >
              <Result from={grouped} rows={8}>
                {(summary) => <Split summary={summary} query={query} since={range.from.slice(0, 10)} />}
              </Result>
            </Section>
          )}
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
        barClass={({ key }) => (dimension === "model" ? backgroundClass[modelLine(key).slot] : "bg-foreground")}
      />
      {totals.length > longestList && (
        <p className="pt-3 text-muted-foreground">
          The {longestList} most expensive of {totals.length}. Use a filter to see others.
        </p>
      )}
      {dimension === "group" && totals.length > 0 && (
        <p className="pt-3 text-muted-foreground">People in several groups count in each of them.</p>
      )}
    </>
  );
}
