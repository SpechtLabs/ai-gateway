"use client";

import { FilterBar } from "@/components/filter-bar";
import { More } from "@/components/more";
import { ScopePicker } from "@/components/scope-picker";
import { Segmented } from "@/components/segmented";
import { useScope } from "@/components/session-context";
import { SessionTable } from "@/components/session-table";
import { RangePicker } from "@/components/spend";
import { Empty, PageHeader, Result } from "@/components/states";
import { withParams } from "@/lib/api/client";
import { usePages } from "@/lib/api/hooks";
import type { SessionList } from "@/lib/api/types.gen";
import { parseQuery } from "@/lib/query/grammar";
import { rangeOf, useUrlState } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";

const sorts = [
  { value: "recent", label: "Newest" },
  { value: "cost", label: "Most expensive" },
] as const;

export function SessionsView() {
  const now = useNow();
  const { everyone, param } = useScope();
  const [query, setQuery] = useUrlState("q");
  const [sort, setSort] = useUrlState("sort", "recent");
  const [rangeValue, setRange] = useUrlState("range", "30");
  const range = rangeOf(rangeValue, now);
  const valid = parseQuery(query).errors.length === 0;

  const pages = usePages<SessionList>(
    valid ? withParams("/api/v1/sessions", { q: query, sort, scope: param, from: range.from, to: range.to }) : null,
    ({ nextPage }) => (nextPage ? { page: nextPage } : undefined),
  );

  return (
    <>
      <PageHeader title="Sessions">
        <ScopePicker />
      </PageHeader>
      <div className="mb-3 flex flex-wrap items-start gap-2">
        <RangePicker value={rangeValue} onChange={setRange} />
        <Segmented label="Order" value={sort === "cost" ? "cost" : "recent"} options={sorts} onChange={setSort} />
        <FilterBar value={query} onChange={setQuery} />
      </div>
      {valid && (
        <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={10}>
          {(sessions) =>
            sessions.length ? (
              <>
                <SessionTable sessions={sessions} now={now} showUser={everyone} />
                <More pages={pages} />
              </>
            ) : (
              <Empty title={query ? "No session matches this filter" : "No sessions in this time"}>
                {query
                  ? "Remove a filter or choose a longer range."
                  : "A session appears here after its first request through the gateway."}
              </Empty>
            )
          }
        </Result>
      )}
    </>
  );
}
