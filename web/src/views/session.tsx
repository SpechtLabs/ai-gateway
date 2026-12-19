"use client";

import { Flag, TriangleAlert } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useState } from "react";
import { Fact, Facts, RequestTable, rowId } from "@/components/request-table";
import { useMe } from "@/components/session-context";
import { Empty, PageHeader, Result, Section } from "@/components/states";
import { Stat } from "@/components/stats";
import { Timeline } from "@/components/timeline";
import { TokenMix } from "@/components/token-mix";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { Money, TimeSpan } from "@/components/values";
import { useApi } from "@/lib/api/hooks";
import type { SessionDetail, UsageEvent } from "@/lib/api/types.gen";
import { compact, count, fullTime, percent } from "@/lib/format";
import { userHref } from "@/lib/navigation";
import { cacheHitRate, totalTokens } from "@/lib/usage";
import { useNow } from "@/lib/use-now";

export function SessionView() {
  const id = useSearchParams().get("id");
  const session = useApi<SessionDetail>(id && `/api/v1/sessions/${encodeURIComponent(id)}`);

  if (!id) {
    return (
      <Empty title="The link names no session">
        Open one from the <Link href="/sessions">list of sessions</Link>.
      </Empty>
    );
  }
  return (
    <>
      <PageHeader title="Session" description={<span className="font-mono break-all">{id}</span>} />
      <Result from={session} rows={10}>
        {(detail) => <Detail key={detail.id} session={detail} />}
      </Result>
    </>
  );
}

function Detail({ session }: { session: SessionDetail }) {
  const now = useNow();
  const { canView } = useMe();
  const [open, setOpen] = useState<string>();
  const { events } = session;
  const agents = new Set(events.flatMap(({ agent }) => agent ?? []));
  const findings = events.filter((event) => event.findings?.length).length;
  const cacheHits = cacheHitRate(session.usage);

  const select = (event: UsageEvent) => {
    setOpen(event.requestId);
    // The row grows when it opens, so scroll after that.
    requestAnimationFrame(() => document.getElementById(rowId(event))?.scrollIntoView({ block: "center" }));
  };

  return (
    <>
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Stat
          label="Cost"
          value={<Money micros={session.costMicros} />}
          hint={`${count(session.requests)} ${session.requests === 1 ? "request" : "requests"}`}
        />
        <Stat
          label="Duration"
          value={<TimeSpan millis={Date.parse(session.endedAt) - Date.parse(session.startedAt)} />}
          hint={`Started ${fullTime(session.startedAt)}`}
        />
        <Stat
          label="Tokens"
          value={compact(totalTokens(session.usage))}
          hint={agents.size ? `${agents.size} ${agents.size === 1 ? "subagent" : "subagents"}` : "No subagents"}
        />
        <Stat
          label="Cache hits"
          value={cacheHits === undefined ? "none" : percent(cacheHits)}
          hint="Share of the input that came from a cache"
        />
      </div>

      <Card size="sm">
        <CardContent className="flex flex-wrap items-center gap-x-8 gap-y-2">
          <Facts>
            <Fact name="User">
              {canView ? (
                <Link href={userHref(session.user)} className="underline underline-offset-4">
                  {session.userName ?? session.user}
                </Link>
              ) : (
                (session.userName ?? session.user)
              )}
            </Fact>
          </Facts>
          <Facts>
            <Fact name="Client">{session.client ?? "unknown"}</Fact>
          </Facts>
          {(session.errors > 0 || findings > 0) && (
            <span className="ml-auto inline-flex gap-1.5">
              {session.errors > 0 && (
                <Badge variant="critical">
                  <TriangleAlert aria-hidden />
                  {session.errors} failed
                </Badge>
              )}
              {findings > 0 && (
                <Badge variant="warning">
                  <Flag aria-hidden />
                  {findings} with findings
                </Badge>
              )}
            </span>
          )}
        </CardContent>
      </Card>

      {events.length === 0 ? (
        <Empty title="No requests are stored for this session">They may be older than the gateway keeps them.</Empty>
      ) : (
        <>
          <Section title="Timeline" description="Each bar is a request. Gray gaps are pauses, not to scale.">
            <Timeline events={events} selected={open} onSelect={select} />
          </Section>
          <Section title="Tokens">
            <TokenMix usage={session.usage} />
          </Section>
          <Section title="Requests" flush>
            <RequestTable events={events} now={now} inSession open={open} onToggle={setOpen} />
          </Section>
        </>
      )}
    </>
  );
}
