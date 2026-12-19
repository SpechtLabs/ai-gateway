"use client";

import { MessagesSquare } from "lucide-react";
import { FilterBar, filterProblem } from "@/components/filter-bar";
import { More } from "@/components/more";
import { ScopePicker } from "@/components/scope-picker";
import { Segmented } from "@/components/segmented";
import { useScope } from "@/components/session-context";
import { SessionTable } from "@/components/session-table";
import { RangePicker } from "@/components/spend";
import { Empty, PageHeader, Panel, Result, Toolbar } from "@/components/states";
import { withParams } from "@/lib/api/client";
import { usePages } from "@/lib/api/hooks";
import type { SessionList } from "@/lib/api/types.gen";
import { rangeOf, useUrlState } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";

const sorts = [
  { value: "recent", label: "Newest" },
  { value: "cost", label: "Most expensive" },
] as const;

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
      <PageHeader title="Sessions" description="One row per conversation, with what it cost.">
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
              <Panel>
                <SessionTable sessions={sessions} now={now} showUser={everyone} />
                <More pages={pages} />
              </Panel>
            ) : (
              <Empty
                icon={MessagesSquare}
                title={filter ? "No session matches this filter" : "No sessions in this time"}
              >
                {filter
                  ? "Loosen the filter or choose a longer range."
                  : "A session appears here after its first request through the gateway."}
              </Empty>
            )
          }
        </Result>
      )}
    </>
  );
}
