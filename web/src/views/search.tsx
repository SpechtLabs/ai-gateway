"use client";

import { Search } from "lucide-react";
import { FilterBar, filterProblem } from "@/components/filter-bar";
import { More } from "@/components/more";
import { RequestTable } from "@/components/request-table";
import { ScopePicker } from "@/components/scope-picker";
import { useScope } from "@/components/session-context";
import { Empty, PageHeader, Panel, Result, Toolbar } from "@/components/states";
import { Button } from "@/components/ui/button";
import { withParams } from "@/lib/api/client";
import { usePages } from "@/lib/api/hooks";
import type { UsageEventList } from "@/lib/api/types.gen";
import { useUrlState } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";

const pageSize = 100;

const examples = [
  { label: "Failed requests", filter: "error" },
  { label: "Over a dollar", filter: "cost > 1" },
  { label: "Slower than two minutes", filter: "duration > 2m" },
  { label: "Rate limited", filter: "status == 429" },
  { label: "Retried elsewhere", filter: "attempts > 1" },
  { label: "Last hour", filter: "started > ago(1h)" },
];

export function SearchView() {
  const now = useNow();
  const { everyone, param } = useScope();
  const [filter, setFilter] = useUrlState("q");

  const pages = usePages<UsageEventList>(
    withParams("/api/v1/usage/events", { q: filter, scope: param, order: "desc", limit: pageSize }),
    ({ items, nextCursor }) => (items.length === pageSize ? { cursor: nextCursor } : undefined),
  );
  const problem = filterProblem(pages.error);

  return (
    <>
      <PageHeader title="Requests" description="Every request that went through the gateway, newest first.">
        <ScopePicker />
      </PageHeader>
      <div className="flex flex-col gap-2">
        <Toolbar>
          <FilterBar value={filter} onChange={setFilter} problem={problem} />
        </Toolbar>
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-xs text-muted-foreground">Try</span>
          {examples.map((example) => (
            <Button
              key={example.filter}
              variant={filter === example.filter ? "secondary" : "outline"}
              size="xs"
              title={example.filter}
              onClick={() => setFilter(filter === example.filter ? "" : example.filter)}
            >
              {example.label}
            </Button>
          ))}
        </div>
      </div>
      {!problem && (
        <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={12}>
          {(events) =>
            events.length ? (
              <Panel>
                <RequestTable events={events} now={now} showUser={everyone} />
                <More pages={pages} />
              </Panel>
            ) : (
              <Empty icon={Search} title={filter ? "No request matches this filter" : "No requests yet"}>
                {filter
                  ? "Loosen the filter. With && every part has to match the same request."
                  : "Requests appear here a few seconds after they finish."}
              </Empty>
            )
          }
        </Result>
      )}
    </>
  );
}
