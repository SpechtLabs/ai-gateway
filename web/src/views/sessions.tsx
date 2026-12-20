"use client";

import Link from "next/link";
import { FilterBar, filterProblem } from "@/components/filter-bar";
import { More } from "@/components/more";
import { ScopePicker } from "@/components/scope-picker";
import { Segmented } from "@/components/segmented";
import { useScope } from "@/components/session-context";
import { SessionTable } from "@/components/session-table";
import { RangePicker } from "@/components/spend";
import { Empty, Figure, PageHeader, Result, Toolbar } from "@/components/states";
import { Button } from "@/components/ui/button";
import { withParams } from "@/lib/api/client";
import { usePages } from "@/lib/api/hooks";
import type { SessionList, SessionTotal } from "@/lib/api/types.gen";
import { count, money, percent } from "@/lib/format";
import { rangeOf, useUrlState } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";

const sorts = [
  { value: "recent", label: "Newest first" },
  { value: "cost", label: "Most expensive first" },
] as const;

/** What every session the filter matches adds up to, also the ones on later pages. */
function SessionsSentence({ total, range }: { total?: SessionTotal; range: number }) {
  // An older gateway doesn't add them up, and the page then starts with the table.
  if (!total) return null;
  return (
    <p className="mb-6 max-w-4xl text-xl leading-snug font-semibold text-pretty">
      <Figure>{count(total.sessions)}</Figure> {total.sessions === 1 ? "session" : "sessions"}{" "}
      {range === 1 ? "today" : `in the last ${range} days`} cost <Figure>{money(total.costMicros)}</Figure> in{" "}
      <Figure>{count(total.requests)}</Figure> {total.requests === 1 ? "request" : "requests"}.{" "}
      {total.errors === 0
        ? "No request failed."
        : `${count(total.errors)} of the requests failed, which is ${percent(total.errors / total.requests)}.`}
    </p>
  );
}

export function SessionsView() {
  const now = useNow();
  const { everyone, param } = useScope();
  const [filter, setFilter] = useUrlState("q");
  const [sort, setSort] = useUrlState("sort", "recent");
  const [rangeValue, setRange] = useUrlState("range", "30");
  const range = rangeOf(rangeValue, now);

  const pages = usePages<SessionList>(
    withParams("/api/v1/sessions", { q: filter, sort, scope: param, from: range.from, to: range.to }),
    ({ nextPage }) => (nextPage ? { page: nextPage } : undefined),
  );
  const problem = filterProblem(pages.error);

  return (
    <>
      <PageHeader
        title="Sessions"
        description="A session is one conversation with a coding agent, from its first request to its last. Open one to see what it cost and why."
      >
        <ScopePicker />
      </PageHeader>
      <Toolbar>
        <FilterBar
          value={filter}
          onChange={setFilter}
          problem={problem}
          placeholder="session.cost > 5 && client == &quot;codex&quot;"
        />
        <Segmented label="Order" value={sort === "cost" ? "cost" : "recent"} options={sorts} onChange={setSort} />
        <RangePicker value={rangeValue} onChange={setRange} />
      </Toolbar>
      {!problem && (
        <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={10}>
          {(sessions) =>
            sessions.length ? (
              <div>
                <SessionsSentence total={(pages.first as SessionList | undefined)?.total} range={range.days} />
                <SessionTable sessions={sessions} now={now} showUser={everyone} />
                <More pages={pages} />
              </div>
            ) : filter ? (
              <Empty
                title="No session matches this filter"
                action={
                  <Button variant="outline" onClick={() => setFilter("")}>
                    Clear the filter
                  </Button>
                }
              >
                Loosen the filter or choose a longer time.
              </Empty>
            ) : (
              <Empty title={range.days === 1 ? "No sessions yet today" : `No sessions in the last ${range.days} days`}>
                A session appears here a few seconds after its first request through the gateway.{" "}
                <Link href="/connect">Set up Claude Code or Codex</Link> to start one.
              </Empty>
            )
          }
        </Result>
      )}
    </>
  );
}
