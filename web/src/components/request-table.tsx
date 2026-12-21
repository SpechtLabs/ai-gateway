"use client";

import { ChevronRight, Flag } from "lucide-react";
import Link from "next/link";
import { Fragment, type ReactNode, useState } from "react";
import { Carried } from "@/components/content";
import { WhyHere } from "@/components/decision";
import { rowTarget } from "@/components/shortcuts";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { CacheHit, Id, ModelName, Moment, Money, Status, TimeSpan, UserName } from "@/components/values";
import type { Finding, UsageEvent } from "@/lib/api/types.gen";
import { compact, count, duration, fullTime, money, timeOfDay } from "@/lib/format";
import { sessionHref } from "@/lib/navigation";
import { agentLabel } from "@/lib/timeline";
import { inputTokens } from "@/lib/usage";
import { cn } from "@/lib/utils";

const kinds = {
  final: "Counted by the provider",
  partial: "The request was cut off, so only a part was counted",
  estimated: "Estimated, because the provider sent no count",
};

export function rowId(event: UsageEvent): string {
  return `request-${event.requestId}`;
}

/**
 * One row per request. Within a session it shows the subagent, elsewhere the
 * user and a link to the session.
 */
export function RequestTable({
  events,
  now,
  inSession = false,
  showUser = false,
  open,
  onToggle,
}: {
  events: UsageEvent[];
  now: number;
  inSession?: boolean;
  showUser?: boolean;
  /** Controls which row is open. Without it the table keeps track itself. */
  open?: string;
  onToggle?: (requestId?: string) => void;
}) {
  const [own, setOwn] = useState<string>();
  const current = onToggle ? open : own;
  const toggle = onToggle ?? setOwn;

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Time</TableHead>
          {showUser && <TableHead>Person</TableHead>}
          {inSession ? <TableHead>Agent</TableHead> : <TableHead className="max-lg:hidden">With</TableHead>}
          <TableHead>Model</TableHead>
          <TableHead>Result</TableHead>
          <TableHead numeric className="max-md:hidden">
            Input
          </TableHead>
          <TableHead
            numeric
            className="max-md:hidden"
            title="The share of the input that was read from a cache, which costs about a tenth"
          >
            Reused
          </TableHead>
          <TableHead numeric className="max-md:hidden">
            Output
          </TableHead>
          <TableHead numeric className="max-xl:hidden" title="How long it took until the answer started">
            First words
          </TableHead>
          <TableHead numeric className="max-sm:hidden">
            Duration
          </TableHead>
          <TableHead numeric>Cost</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {events.map((event) => {
          const expanded = current === event.requestId;
          return (
            <Fragment key={event.requestId}>
              <TableRow id={rowId(event)} className={cn("scroll-mt-20", expanded && "border-b-0")}>
                <TableCell>
                  <button
                    type="button"
                    aria-expanded={expanded}
                    aria-label={`Details of the request at ${timeOfDay(event.startedAt, true)}`}
                    {...rowTarget}
                    onClick={() => toggle(expanded ? undefined : event.requestId)}
                    className="flex items-baseline gap-1 font-semibold after:absolute after:inset-0"
                  >
                    <ChevronRight
                      aria-hidden
                      className={cn("size-4 shrink-0 self-center transition-transform", expanded && "rotate-90")}
                    />
                    {inSession ? (
                      <time dateTime={event.startedAt} title={fullTime(event.startedAt)}>
                        {timeOfDay(event.startedAt, true)}
                      </time>
                    ) : (
                      <Moment time={event.startedAt} now={now} />
                    )}
                  </button>
                </TableCell>
                {showUser && (
                  <TableCell className="max-w-44 truncate">
                    <UserName id={event.user} name={event.userName} />
                  </TableCell>
                )}
                {inSession ? (
                  <TableCell className="max-w-44 truncate whitespace-nowrap">
                    {event.agent ? (
                      <span title={event.agent}>{agentLabel(event.agent, event.agentName)}</span>
                    ) : (
                      <span className="text-muted-foreground">main</span>
                    )}
                  </TableCell>
                ) : (
                  <TableCell className="whitespace-nowrap max-lg:hidden">{event.client ?? "unknown"}</TableCell>
                )}
                <TableCell>
                  <ModelName model={event.model} />
                </TableCell>
                <TableCell className="whitespace-nowrap">
                  <Status status={event.status} error={event.error} />
                  {event.findings?.length ? (
                    <Badge variant="warning" className="ml-1.5">
                      <Flag aria-hidden />
                      {event.findings.length === 1 ? event.findings[0].decision : `${event.findings.length} findings`}
                    </Badge>
                  ) : null}
                </TableCell>
                <TableCell numeric className="max-md:hidden">
                  {compact(inputTokens(event.usage))}
                </TableCell>
                <TableCell numeric className="max-md:hidden">
                  <CacheHit usage={event.usage} />
                </TableCell>
                <TableCell numeric className="max-md:hidden">
                  {compact(event.usage.output)}
                </TableCell>
                <TableCell numeric className="max-xl:hidden">
                  <TimeSpan millis={event.firstByteMillis} />
                </TableCell>
                <TableCell numeric className="max-sm:hidden">
                  <TimeSpan millis={event.durationMillis} />
                </TableCell>
                <TableCell numeric>
                  <Money micros={event.costMicros} />
                </TableCell>
              </TableRow>
              {expanded && (
                <tr className="relative isolate border-b before:absolute before:inset-y-0 before:-right-3 before:-left-3 before:-z-10 before:bg-muted">
                  <td colSpan={11} className="pt-1 pb-5 pl-5 whitespace-normal [overflow-wrap:anywhere]">
                    {/* The table may be wider than a phone. The details stay as wide as the screen. */}
                    <div className="sticky left-0 max-sm:w-[calc(100vw-3.5rem)]">
                      <Details event={event} inSession={inSession} />
                    </div>
                  </td>
                </tr>
              )}
            </Fragment>
          );
        })}
      </TableBody>
    </Table>
  );
}

function Details({ event, inSession }: { event: UsageEvent; inSession: boolean }) {
  const { usage } = event;
  return (
    <div className="grid max-w-6xl grid-cols-1 gap-x-10 gap-y-3 md:grid-cols-2 xl:grid-cols-3">
      <Facts>
        <Fact name="Request">
          <Id value={event.requestId} what="the request ID" />
        </Fact>
        {!inSession && event.session && (
          <Fact name="Session">
            <Link href={sessionHref(event.session)} className="link inline-flex max-w-full">
              <Id value={event.session} />
            </Link>
          </Fact>
        )}
        <Fact name="Started">{fullTime(event.startedAt)}</Fact>
        <Fact name="With">{[event.client ?? "unknown", event.clientVersion].filter(Boolean).join(" ")}</Fact>
        <Fact name="Path called">{event.endpoint}</Fact>
        {event.tags?.length ? <Fact name="Tags">{event.tags.join(", ")}</Fact> : null}
      </Facts>
      <Facts>
        {event.requestedModel !== event.model && <Fact name="Asked for">{event.requestedModel}</Fact>}
        <Fact name="Provider">{event.upstream}</Fact>
        <Fact name="Keeps prompts">{event.retention}</Fact>
        <Fact name="Tries">
          {event.attempts === 1 ? "1, the first provider answered" : `${event.attempts}, earlier ones failed`}
        </Fact>
        <Fact name="First words">after {duration(event.firstByteMillis)}</Fact>
        <Fact name="Groups">{event.groups?.join(", ") || "none"}</Fact>
      </Facts>
      <Facts>
        <Fact name="New input">{count(usage.input)}</Fact>
        <Fact name="Reused input">{count(usage.cacheRead)}</Fact>
        <Fact name="Kept for reuse">
          {count(usage.cacheWrite)}
          {usage.cacheWrite1h > 0 && ` for 5 minutes, ${count(usage.cacheWrite1h)} for an hour`}
        </Fact>
        <Fact name="Output">{count(usage.output)}</Fact>
        <Fact name="Cost">
          {money(event.costMicros)}. {kinds[event.kind]}.
        </Fact>
      </Facts>
      <div className="space-y-3 md:col-span-2 xl:col-span-3">
        <WhyHere event={event} />
        <Carried event={event} />
      </div>
      {event.findings?.length ? (
        <ul className="md:col-span-2 xl:col-span-3">
          {event.findings.map((finding) => (
            <FindingLine key={`${finding.rule}-${finding.reason}-${finding.detector}`} finding={finding} />
          ))}
        </ul>
      ) : null}
    </div>
  );
}

function FindingLine({ finding }: { finding: Finding }) {
  return (
    <li className="flex flex-wrap items-baseline gap-x-2">
      <Badge variant="warning">
        <Flag aria-hidden />
        {finding.decision}
      </Badge>
      <span>{finding.reason}</span>
      {finding.detector && <span className="text-muted-foreground">found by {finding.detector}</span>}
      {finding.rule && <code className="font-mono text-sm text-muted-foreground">{finding.rule}</code>}
    </li>
  );
}

export function Facts({ children }: { children: ReactNode }) {
  return <dl className="grid grid-cols-[7.5rem_minmax(0,1fr)] content-start gap-x-3 gap-y-1">{children}</dl>;
}

export function Fact({ name, children }: { name: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{name}</dt>
      <dd>{children}</dd>
    </>
  );
}
