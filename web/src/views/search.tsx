"use client";

import Link from "next/link";
import { useState } from "react";
import { RefusedById } from "@/components/decision";
import { FilterBar, filterProblem } from "@/components/filter-bar";
import { More } from "@/components/more";
import { RequestTable } from "@/components/request-table";
import { useScope } from "@/components/session-context";
import { RangePicker } from "@/components/spend";
import { Empty, Result } from "@/components/states";
import { Button } from "@/components/ui/button";
import { withParams } from "@/lib/api/client";
import { usePages } from "@/lib/api/hooks";
import type { UsageEventList } from "@/lib/api/types.gen";
import { requestIdIn } from "@/lib/decision";
import { rangeOf, useUrlState } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";
import { cn } from "@/lib/utils";
import { Refusals } from "@/views/refusals";

const pageSize = 100;

const examples = [
  { label: "Failed", filter: "error" },
  { label: "Cost over a dollar", filter: "cost > 1" },
  { label: "Took over two minutes", filter: "duration > 2m" },
  { label: "Provider was too busy", filter: "status == 429" },
  { label: "Needed a second provider", filter: "attempts > 1" },
  { label: "In the last hour", filter: "started > ago(1h)" },
];

/**
 * Single requests, as a list of the Sessions page: the ones that ran, with a
 * filter, or the ones the gateway refused before they started.
 */
export function RequestList({ refused }: { refused: boolean }) {
  const now = useNow();
  const { everyone, param } = useScope();
  const [filter, setUrlFilter] = useUrlState("q");
  // Someone who pastes nothing but a request ID means that request.
  const setFilter = (text: string) => {
    const id = requestIdIn(text);
    setUrlFilter(id && !text.includes("==") ? `request == "${id}"` : text);
  };
  // A link that wants to show one example, such as a failover on the Providers page, asks for the first row open.
  const [wanted] = useUrlState("open");
  // Requests that ran are narrowed by the filter. Refused ones have no filter, so they get the time picker of the other lists.
  const [rangeValue, setRange] = useUrlState("range", "7");
  const [chosen, setChosen] = useState<{ id?: string }>();

  const pages = usePages<UsageEventList>(
    refused ? null : withParams("/api/v1/usage/events", { q: filter, scope: param, order: "desc", limit: pageSize }),
    ({ items, nextCursor }) => (items.length === pageSize ? { cursor: nextCursor } : undefined),
  );
  const problem = filterProblem(pages.error);

  return (
    <>
      {refused && (
        <div className="flex justify-end">
          <RangePicker value={rangeValue} onChange={setRange} />
        </div>
      )}
      {refused && <Refusals everyone={everyone} now={now} range={rangeOf(rangeValue, now)} />}
      <div className={cn("space-y-3", refused && "hidden")}>
        <FilterBar value={filter} onChange={setFilter} problem={problem} />
        <div className="flex flex-wrap items-center gap-x-1 gap-y-1.5">
          <span className="mr-2 text-sm text-muted-foreground">Show only</span>
          {examples.map((example) => (
            <button
              key={example.filter}
              type="button"
              aria-pressed={filter === example.filter}
              title={example.filter}
              onClick={() => setFilter(filter === example.filter ? "" : example.filter)}
              className={cn(
                "h-7 rounded-sm px-2 text-sm font-semibold underline decoration-1 underline-offset-4 hover:decoration-2",
                filter === example.filter && "bg-foreground text-background no-underline",
              )}
            >
              {example.label}
            </button>
          ))}
        </div>
      </div>
      {!refused && !problem && (
        <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={12}>
          {(events) =>
            events.length ? (
              <div>
                <RequestTable
                  events={events}
                  now={now}
                  showUser={everyone}
                  open={chosen ? chosen.id : wanted === "first" ? events[0].requestId : undefined}
                  onToggle={(id) => setChosen({ id })}
                />
                <More pages={pages} />
              </div>
            ) : filter ? (
              <NoMatch filter={filter} clear={() => setFilter("")} />
            ) : (
              <Empty title="No requests yet">
                A request appears here a few seconds after it finishes.{" "}
                <Link href="/connect">Set up Claude Code or Codex</Link> to send the first one.
              </Empty>
            )
          }
        </Result>
      )}
    </>
  );
}

function NoMatch({ filter, clear }: { filter: string; clear: () => void }) {
  const id = requestIdIn(filter);
  const none = id ? (
    <Empty
      title="The gateway has no request with this ID"
      action={
        <Button variant="outline" onClick={clear}>
          Clear the filter
        </Button>
      }
    >
      Check the ID. A request appears a few seconds after it finishes, and the gateway keeps only the first six refusals
      of a person per minute.
    </Empty>
  ) : (
    <Empty
      title="No request matches this filter"
      action={
        <Button variant="outline" onClick={clear}>
          Clear the filter
        </Button>
      }
    >
      With && every part has to be true for the same request. Try fewer parts.
    </Empty>
  );
  return id ? <RefusedById id={id} otherwise={none} /> : none;
}
