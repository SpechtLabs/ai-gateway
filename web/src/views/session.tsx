"use client";

import { Flag, TriangleAlert } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useState } from "react";
import { Fact, Facts, RequestTable, rowId } from "@/components/request-table";
import { useMe } from "@/components/session-context";
import { Empty, PageHeader, Result, Section } from "@/components/states";
import { Timeline } from "@/components/timeline";
import { TokenMix } from "@/components/token-mix";
import { Badge } from "@/components/ui/badge";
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
        Open one from the{" "}
        <Link href="/sessions" className="underline">
          list of sessions
        </Link>
        .
      </Empty>
    );
  }
  return (
    <>
      <PageHeader title="Session">
        <span className="font-mono break-all text-ink-soft">{id}</span>
      </PageHeader>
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
      <div className="mb-6 grid gap-x-10 gap-y-1 border-y border-line py-3 md:grid-cols-[auto_1fr_1fr]">
        <div className="pr-6">
          <Money micros={session.costMicros} className="text-figure font-semibold" />
          <p className="text-ink-soft">
            {count(session.requests)} {session.requests === 1 ? "request" : "requests"},{" "}
            {compact(totalTokens(session.usage))} tokens
          </p>
        </div>
        <Facts>
          <Fact name="User">
            {canView ? (
              <Link href={userHref(session.user)} className="underline">
                {session.userName ?? session.user}
              </Link>
            ) : (
              (session.userName ?? session.user)
            )}
          </Fact>
          <Fact name="Client">{session.client ?? "unknown"}</Fact>
          <Fact name="Started">{fullTime(session.startedAt)}</Fact>
        </Facts>
        <Facts>
          <Fact name="Duration">
            <TimeSpan millis={Date.parse(session.endedAt) - Date.parse(session.startedAt)} />
          </Fact>
          <Fact name="Subagents">{agents.size || "none"}</Fact>
          <Fact name="Cache hits">{cacheHits === undefined ? "no input" : percent(cacheHits)}</Fact>
          {(session.errors > 0 || findings > 0) && (
            <Fact name="Attention">
              <span className="inline-flex gap-1.5">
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
            </Fact>
          )}
        </Facts>
      </div>

      {events.length === 0 ? (
        <Empty title="No requests are stored for this session">They may be older than the gateway keeps them.</Empty>
      ) : (
        <>
          <Section
            title="Timeline"
            aside={<span className="text-small text-ink-soft">Gray gaps are pauses, not to scale</span>}
          >
            <Timeline events={events} selected={open} onSelect={select} />
          </Section>
          <Section title="Tokens">
            <TokenMix usage={session.usage} />
          </Section>
          <Section title="Requests">
            <RequestTable events={events} now={now} inSession open={open} onToggle={setOpen} />
          </Section>
        </>
      )}
    </>
  );
}
