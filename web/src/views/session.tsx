"use client";

import { Flag, TriangleAlert } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useState } from "react";
import { CopyButton } from "@/components/copy";
import { RequestTable, rowId } from "@/components/request-table";
import { useMe } from "@/components/session-context";
import { Empty, Figure, PageHeader, Result, Section } from "@/components/states";
import { Timeline } from "@/components/timeline";
import { TokenMix } from "@/components/token-mix";
import { Badge } from "@/components/ui/badge";
import { useApi } from "@/lib/api/hooks";
import type { SessionDetail, UsageEvent } from "@/lib/api/types.gen";
import { count, duration, fullTime, moment, money } from "@/lib/format";
import { userHref } from "@/lib/navigation";
import { useNow } from "@/lib/use-now";

const back = { href: "/sessions", label: "Sessions" };

export function SessionView() {
  const id = useSearchParams().get("id");
  const session = useApi<SessionDetail>(id && `/api/v1/sessions/${encodeURIComponent(id)}`);

  if (!id) {
    return (
      <Empty title="This link names no session">
        Open one from the <Link href="/sessions">list of sessions</Link>.
      </Empty>
    );
  }
  if (!session.data) {
    return (
      <>
        <PageHeader back={back} title="Session" />
        <Result from={session} rows={10}>
          {() => null}
        </Result>
      </>
    );
  }
  return <Detail key={session.data.id} session={session.data} />;
}

function Detail({ session }: { session: SessionDetail }) {
  const now = useNow();
  const { canView } = useMe();
  const [open, setOpen] = useState<string>();
  const { events } = session;
  const agents = new Set(events.flatMap(({ agent }) => agent ?? []));
  const findings = events.filter((event) => event.findings?.length).length;
  const who = session.userName ?? session.user;

  const select = (event: UsageEvent) => {
    setOpen(event.requestId);
    // The row grows when it opens, so scroll after that.
    requestAnimationFrame(() => document.getElementById(rowId(event))?.scrollIntoView({ block: "center" }));
  };

  return (
    <>
      <PageHeader
        back={back}
        title={<span title={fullTime(session.startedAt)}>Session of {moment(session.startedAt, now)}</span>}
        lead={
          <>
            <Figure>{money(session.costMicros)}</Figure> for <Figure>{count(session.requests)}</Figure>{" "}
            {session.requests === 1 ? "request" : "requests"} in{" "}
            <Figure>{duration(Date.parse(session.endedAt) - Date.parse(session.startedAt))}</Figure>
            {session.client && `, with ${session.client}`}
            {agents.size > 0 && ` and ${agents.size} ${agents.size === 1 ? "subagent" : "subagents"}`}.
          </>
        }
        description={
          <>
            By{" "}
            {canView ? (
              <Link href={userHref(session.user)} className="link text-foreground">
                {who}
              </Link>
            ) : (
              who
            )}
            . Its ID is <code className="font-mono text-sm break-all text-foreground">{session.id}</code>
            <CopyButton text={session.id} what="the session ID" className="align-middle" />
          </>
        }
      />

      {(session.errors > 0 || findings > 0) && (
        <ul className="-mt-4 space-y-1">
          {session.errors > 0 && (
            <li>
              <Badge variant="critical">
                <TriangleAlert aria-hidden />
                {session.errors === 1 ? "1 request failed" : `${session.errors} requests failed`}
              </Badge>
            </li>
          )}
          {findings > 0 && (
            <li>
              <Badge variant="warning">
                <Flag aria-hidden />
                {findings === 1 ? "A policy flagged 1 request" : `A policy flagged ${findings} requests`}
              </Badge>
            </li>
          )}
        </ul>
      )}

      {events.length === 0 ? (
        <Empty title="The requests of this session are gone">They are older than the gateway keeps them.</Empty>
      ) : (
        <>
          <Section
            title="How it went"
            description="Each bar is a request. The pale start of a bar is the wait for the first words. Grey gaps are pauses, cut short."
          >
            <Timeline events={events} selected={open} onSelect={select} />
          </Section>
          <Section
            title="What was counted"
            description="Tokens are the pieces of text a model reads and writes. Reused input costs about a tenth of new input."
          >
            <TokenMix usage={session.usage} />
          </Section>
          <Section title="Every request">
            <RequestTable events={events} now={now} inSession open={open} onToggle={setOpen} />
          </Section>
        </>
      )}
    </>
  );
}
