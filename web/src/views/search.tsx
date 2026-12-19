"use client";

import { FilterBar } from "@/components/filter-bar";
import { More } from "@/components/more";
import { RequestTable } from "@/components/request-table";
import { ScopePicker } from "@/components/scope-picker";
import { useScope } from "@/components/session-context";
import { Empty, PageHeader, Result } from "@/components/states";
import { withParams } from "@/lib/api/client";
import { usePages } from "@/lib/api/hooks";
import type { UsageEventList } from "@/lib/api/types.gen";
import { parseQuery } from "@/lib/query/grammar";
import { useUrlState } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";

const pageSize = 100;

const examples = ["status:error", "cost:>1", "duration:>2m", "model:opus client:claude-code"];

export function SearchView() {
  const now = useNow();
  const { everyone, param } = useScope();
  const [query, setQuery] = useUrlState("q");
  const valid = parseQuery(query).errors.length === 0;

  const pages = usePages<UsageEventList>(
    valid ? withParams("/api/v1/usage/events", { q: query, scope: param, order: "desc", limit: pageSize }) : null,
    ({ items, nextCursor }) => (items.length === pageSize ? { cursor: nextCursor } : undefined),
  );

  return (
    <>
      <PageHeader title="Search requests">
        <ScopePicker />
      </PageHeader>
      <div className="mb-3 flex">
        <FilterBar value={query} onChange={setQuery} />
      </div>
      {!query && (
        <p className="mb-3 flex flex-wrap gap-x-3 text-ink-soft">
          Try
          {examples.map((example) => (
            <button
              key={example}
              type="button"
              onClick={() => setQuery(example)}
              className="font-mono text-ink underline"
            >
              {example}
            </button>
          ))}
        </p>
      )}
      {valid && (
        <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={12}>
          {(events) =>
            events.length ? (
              <>
                <RequestTable events={events} now={now} showUser={everyone} />
                <More pages={pages} />
              </>
            ) : (
              <Empty title={query ? "No request matches this filter" : "No requests yet"}>
                {query
                  ? "Remove a filter. Every filter has to match the same request."
                  : "Requests appear here a few seconds after they finish."}
              </Empty>
            )
          }
        </Result>
      )}
    </>
  );
}
