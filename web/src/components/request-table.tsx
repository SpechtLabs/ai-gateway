"use client";

import { ChevronRight, Flag } from "lucide-react";
import Link from "next/link";
import { Fragment, type ReactNode, useState } from "react";
import { rowTarget } from "@/components/shortcuts";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { CacheHit, ModelName, Moment, Money, Status, TimeSpan, UserName } from "@/components/values";
import type { Finding, UsageEvent } from "@/lib/api/types.gen";
import { compact, count, duration, fullTime, money, timeOfDay } from "@/lib/format";
import { sessionHref } from "@/lib/navigation";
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
        <TableRow className="hover:bg-transparent">
          <TableHead>Time</TableHead>
          {showUser && <TableHead>User</TableHead>}
          {inSession ? <TableHead>Agent</TableHead> : <TableHead className="max-lg:hidden">Client</TableHead>}
          <TableHead>Model</TableHead>
          <TableHead>Status</TableHead>
          <TableHead numeric className="max-md:hidden">
            Input
          </TableHead>
          <TableHead numeric className="max-md:hidden">
            Cache hits
          </TableHead>
          <TableHead numeric className="max-md:hidden">
            Output
          </TableHead>
          <TableHead numeric className="max-2xl:hidden">
            First byte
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
              <TableRow id={rowId(event)} className={cn("scroll-mt-16", expanded && "border-b-0 bg-muted/50")}>
                <TableCell>
                  <button
                    type="button"
                    aria-expanded={expanded}
                    aria-label={`Details of the request at ${timeOfDay(event.startedAt, true)}`}
                    {...rowTarget}
                    onClick={() => toggle(expanded ? undefined : event.requestId)}
                    className="flex items-baseline gap-1 after:absolute after:inset-0"
                  >
                    <ChevronRight
                      aria-hidden
                      className={cn(
                        "size-3.5 shrink-0 self-center text-muted-foreground transition-transform",
                        expanded && "rotate-90",
                      )}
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
                  <TableCell className="whitespace-nowrap">
                    {event.agent ?? <span className="text-muted-foreground">main</span>}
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
                <TableCell numeric className="max-2xl:hidden">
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
                <tr className="border-b bg-muted/50">
                  <td colSpan={11} className="px-4 pt-1 pb-4 pl-9">
                    <Details event={event} inSession={inSession} />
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
    <div className="grid max-w-5xl gap-x-10 gap-y-2 md:grid-cols-2 xl:grid-cols-3">
      <Facts>
        <Fact name="Request">
          <span className="font-mono break-all">{event.requestId}</span>
        </Fact>
        {!inSession && event.session && (
          <Fact name="Session">
            <Link href={sessionHref(event.session)} className="font-mono break-all underline">
              {event.session}
            </Link>
          </Fact>
        )}
        <Fact name="Started">{fullTime(event.startedAt)}</Fact>
        <Fact name="Client">{[event.client ?? "unknown", event.clientVersion].filter(Boolean).join(" ")}</Fact>
        <Fact name="API">{event.endpoint}</Fact>
      </Facts>
      <Facts>
        {event.requestedModel !== event.model && <Fact name="Asked for">{event.requestedModel}</Fact>}
        <Fact name="Upstream">{event.upstream}</Fact>
        <Fact name="Retention">{event.retention}</Fact>
        <Fact name="Attempts">{event.attempts}</Fact>
        <Fact name="First byte">{duration(event.firstByteMillis)}</Fact>
        <Fact name="Groups">{event.groups?.join(", ") || "none"}</Fact>
      </Facts>
      <Facts>
        <Fact name="New input">{count(usage.input)}</Fact>
        <Fact name="Cache read">{count(usage.cacheRead)}</Fact>
        <Fact name="Cache write">
          {count(usage.cacheWrite)}
          {usage.cacheWrite1h > 0 && ` for 5 minutes, ${count(usage.cacheWrite1h)} for an hour`}
        </Fact>
        <Fact name="Output">{count(usage.output)}</Fact>
        <Fact name="Cost">
          {money(event.costMicros)}. {kinds[event.kind]}.
        </Fact>
      </Facts>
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
      {finding.rule && <code className="font-mono text-xs text-muted-foreground">{finding.rule}</code>}
    </li>
  );
}

export function Facts({ children }: { children: ReactNode }) {
  return <dl className="grid grid-cols-[5.5rem_minmax(0,1fr)] content-start gap-x-3 gap-y-0.5">{children}</dl>;
}

export function Fact({ name, children }: { name: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{name}</dt>
      <dd>{children}</dd>
    </>
  );
}
