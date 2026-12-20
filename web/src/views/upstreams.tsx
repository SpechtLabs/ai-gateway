"use client";

import { Check, TriangleAlert } from "lucide-react";
import { type ReactNode, useState } from "react";
import {
  BreakLine,
  Failovers,
  type Pick,
  SideLegend,
  Timetable,
  VerdictSentence,
  WaitStrip,
} from "@/components/health";
import { Meter } from "@/components/meter";
import { Segmented } from "@/components/segmented";
import { type Bucket, Sparkline } from "@/components/sparkline";
import { Empty, ErrorNote, Figure, PageHeader, Result, Section } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Moment } from "@/components/values";
import { withParams } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type {
  Break,
  HealthReport,
  Pool,
  Upstream,
  UpstreamList,
  UsageSummary,
  UsageSummaryRow,
} from "@/lib/api/types.gen";
import { compact, count, duration, percent, timeOfDay } from "@/lib/format";
import { breaksOf, type Step, stepsOf, sumSteps, typicalWait, verdictOf } from "@/lib/health";
import { useUrlState } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";
import { cn } from "@/lib/utils";

const refresh = 10_000;
const hour = 3_600_000;
const hours = 24;

// How far the timetable looks back, and how long one of its columns is.
const spans = [
  { value: "1", label: "Last hour", words: "the last hour", stepSeconds: 120 },
  { value: "24", label: "24 hours", words: "the last 24 hours", stepSeconds: 1_800 },
  { value: "168", label: "7 days", words: "the last 7 days", stepSeconds: 10_800 },
] as const;

function skippedNow(upstream: Upstream, now: number) {
  return upstream.skipped?.filter(({ until }) => Date.parse(until) > now) ?? [];
}

export function UpstreamsView() {
  const now = useNow(refresh);
  const upstreams = useApi<UpstreamList>("/api/v1/upstreams", refresh);
  // Whole hours, so that the gateway can answer from its hourly totals.
  const end = (Math.floor(now / hour) + 1) * hour;
  const traffic = useApi<UsageSummary>(
    withParams("/api/v1/usage/summary", {
      groupBy: "hour,upstream",
      from: new Date(end - hours * hour).toISOString(),
      to: new Date(end).toISOString(),
    }),
    60_000,
  );
  // The health report is new, and an older gateway doesn't have it. The page then shows what it always did.
  const [spanValue, setSpan] = useUrlState("time", "24");
  const span = spans.find(({ value }) => value === spanValue) ?? spans[1];
  const stepMillis = span.stepSeconds * 1_000;
  const until = (Math.floor(now / stepMillis) + 1) * stepMillis;
  const health = useApi<HealthReport>(
    withParams("/api/v1/health", {
      from: new Date(until - Number(span.value) * hour).toISOString(),
      to: new Date(until).toISOString(),
      stepSeconds: span.stepSeconds,
    }),
    30_000,
  );
  const report = health.data;
  const [at, setAt] = useState<number>();
  const [picked, setPicked] = useState<number>();
  const pick: Pick = {
    at,
    picked,
    point: setAt,
    press: (index) => setPicked(index === picked ? undefined : index),
  };

  const items = upstreams.data?.items ?? [];
  const troubled = items.filter((upstream) => skippedNow(upstream, now).length > 0);
  const callsTo = (name: string) => (report ? sumSteps(stepsOf(report, name)).attempts : undefined);
  const unused = items.filter(({ name }) => callsTo(name) === 0);
  // Every provider shares one scale for the wait, so that a slow one stands out.
  const slowest = report
    ? Math.max(1_000, ...report.buckets.filter(({ upstream }) => upstream).map((bucket) => bucket.firstByteP95Millis))
    : 0;

  return (
    <>
      <PageHeader
        title="Providers"
        lead={
          upstreams.data && items.length > 0 ? (
            troubled.length === 0 ? (
              <>
                The gateway passes over none of its <Figure>{items.length}</Figure> providers.
                {unused.length > 0 &&
                  unused.length < items.length &&
                  ` ${unused.length === 1 ? "One" : count(unused.length)} of them had no calls in ${span.words}, so nothing shows whether ${unused.length === 1 ? "it answers" : "they answer"}.`}
              </>
            ) : (
              <>
                <Figure>{items.length - troubled.length}</Figure> of <Figure>{items.length}</Figure> providers answer
                every model. The gateway passes over {troubled.map(({ name }) => name).join(" and ")} for some.
              </>
            )
          ) : undefined
        }
        description={`A provider is a service the gateway sends requests to. This page checks them every ${refresh / 1_000} seconds.`}
      >
        {report && (
          <Segmented
            label="Time"
            value={span.value}
            options={spans}
            onChange={(value) => {
              setPicked(undefined);
              setSpan(value);
            }}
          />
        )}
      </PageHeader>
      {/* A gateway without the report answers 404, and the page goes without. Any other failure is said. */}
      {!report && health.error && health.error.status !== 404 && (
        <Section title="What failed, and on whose side">
          <ErrorNote error={health.error} retry={health.reload} />
        </Section>
      )}
      {report && (
        <>
          <Section
            title="What failed, and on whose side"
            description="Every failed request is put on one of four sides, so that you know whether to act, to wait, or to do nothing."
          >
            <div className={health.loading ? "opacity-50" : undefined} aria-busy={health.loading}>
              <VerdictSentence verdict={verdictOf(report)} span={span.words} now={now} />
              <div className="mt-6">
                <SideLegend report={report} />
              </div>
              <div className="mt-8">
                <Timetable
                  report={report}
                  providers={items.map(({ name }) => name)}
                  pick={pick}
                  now={now}
                  stateOf={(name) => {
                    const upstream = items.find((item) => item.name === name);
                    return upstream ? <State skipped={skippedNow(upstream, now).length} calls={callsTo(name)} /> : null;
                  }}
                />
              </div>
            </div>
          </Section>
          <Section
            title="Requests that had to change provider"
            description="When a call fails, the gateway tries again or goes to the next provider of the model. The person waits longer and usually notices nothing else."
          >
            <Failovers report={report} />
          </Section>
        </>
      )}
      <Result from={upstreams} rows={8}>
        {({ items: list }) =>
          list.length ? (
            <ul className="flex flex-col gap-10">
              {list.map((upstream) => (
                <UpstreamRow
                  key={upstream.name}
                  upstream={upstream}
                  now={now}
                  traffic={trafficOf(traffic.data?.items ?? [], upstream.name, end)}
                  health={
                    report && {
                      steps: stepsOf(report, upstream.name),
                      breaks: breaksOf(report.breaks, upstream.name),
                      slowest,
                      words: span.words,
                      pick,
                    }
                  }
                />
              ))}
            </ul>
          ) : (
            <Empty title="The gateway knows no provider yet">
              An operator adds them under upstreams in the gateway's configuration.
            </Empty>
          )
        }
      </Result>
    </>
  );
}

/**
 * What a provider is doing. `calls` are the calls to it in the time the page
 * looks at: without a single one, nothing shows that it answers, so the page
 * doesn't say so.
 */
function State({ skipped, calls }: { skipped: number; calls?: number }) {
  if (skipped === 0 && calls === 0) return <Badge>No calls in this time</Badge>;
  return skipped > 0 ? (
    <Badge variant="warning">
      <TriangleAlert aria-hidden />
      Passed over for {skipped === 1 ? "one model" : `${skipped} models`}
    </Badge>
  ) : (
    <Badge variant="good">
      <Check aria-hidden />
      Answering
    </Badge>
  );
}

interface Health {
  steps: Step[];
  breaks: Break[];
  slowest: number;
  words: string;
  pick: Pick;
}

interface Traffic {
  buckets: Bucket[];
  requests: number;
  /** Failed requests that the provider caused. A used-up budget or a wrong request isn't one. */
  errors: number;
  /** Requests that needed more than one provider. */
  failovers: number;
  firstByteMillis: number;
}

/** The last day of one provider, hour by hour. Hours without requests stay in as gaps. */
function trafficOf(rows: UsageSummaryRow[], upstream: string, end: number): Traffic {
  const byHour = new Map(
    rows.filter(({ key }) => key.upstream === upstream).map((row) => [Date.parse(row.key.hour), row]),
  );
  const traffic: Traffic = { buckets: [], requests: 0, errors: 0, failovers: 0, firstByteMillis: 0 };
  for (let at = end - hours * hour; at < end; at += hour) {
    const row = byHour.get(at);
    traffic.buckets.push({ label: timeOfDay(at), value: row?.requests ?? 0, bad: row?.upstreamErrors ?? 0 });
    traffic.requests += row?.requests ?? 0;
    traffic.errors += row?.upstreamErrors ?? 0;
    traffic.failovers += row?.failovers ?? 0;
    traffic.firstByteMillis += row?.firstByteMillis ?? 0;
  }
  return traffic;
}

function UpstreamRow({
  upstream,
  now,
  traffic,
  health,
}: {
  upstream: Upstream;
  now: number;
  traffic: Traffic;
  health?: Health;
}) {
  const skipped = skippedNow(upstream, now);
  // The report knows why a model is out. Without it the page only knows that it is.
  const open = new Map(health?.breaks.filter((entry) => !entry.closedAt).map((entry) => [entry.model, entry]));
  const earlier = health?.breaks.filter((entry) => entry.closedAt) ?? [];
  return (
    <li className="grid gap-x-12 gap-y-5 border-t-2 border-foreground pt-3 lg:grid-cols-[20rem_minmax(0,1fr)]">
      <div>
        <h2 className="text-xl leading-tight font-bold">{upstream.name}</h2>
        <p className="mt-1">
          <State skipped={skipped.length} calls={health ? sumSteps(health.steps).attempts : undefined} />
        </p>
        <dl className="mt-3 grid grid-cols-[7.5rem_minmax(0,1fr)] gap-x-3 gap-y-1">
          <Fact name="Service">{upstream.type}</Fact>
          <Fact name="Billed">
            {/* An older gateway doesn't say, and then the row would claim something nobody checked. */}
            {upstream.mock === undefined
              ? "unknown"
              : upstream.mock
                ? "No. A test provider that makes up its answers"
                : "Yes, a real provider"}
          </Fact>
          <Fact name="Works in">{upstream.residency}</Fact>
          <Fact name="Keeps prompts">{upstream.retention || "unknown"}</Fact>
          <Fact name="Last answer">
            {upstream.provenAt ? <Moment time={upstream.provenAt} now={now} /> : "None yet, so nothing is proven"}
            {upstream.provenAt && upstream.provenBy && (
              <span className="block text-muted-foreground">{upstream.provenBy}</span>
            )}
          </Fact>
        </dl>
      </div>
      <div className="min-w-0 space-y-5">
        {skipped.map(({ model, until }) => {
          const entry = open.get(model);
          return entry ? (
            <BreakLine key={model} entry={{ ...entry, until }} now={now} />
          ) : (
            <p key={model}>
              <Badge variant="warning">
                <TriangleAlert aria-hidden />
                {model}
              </Badge>{" "}
              failed here. The gateway sends it elsewhere and tries here again in {duration(Date.parse(until) - now)}.
            </p>
          );
        })}
        {upstream.pools && upstream.pools.length > 0 && (
          <div>
            <h3 className="mb-2 font-bold">Quota in use, in tokens a minute</h3>
            <div className="space-y-2">
              {upstream.pools.map((pool) => (
                <PoolRow key={pool.model} pool={pool} />
              ))}
            </div>
          </div>
        )}
        {health ? (
          <Waits health={health} />
        ) : (
          <div>
            <h3 className="mb-2 font-bold">Requests an hour, last {hours} hours</h3>
            <div className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-x-10 gap-y-3 max-sm:grid-cols-1">
              <Sparkline buckets={traffic.buckets} label={`Requests to ${upstream.name} by hour`} />
              <dl className="flex gap-8 tabular-nums">
                <Tally name="Requests">{compact(traffic.requests)}</Tally>
                <Tally name="Failed here" warn={traffic.requests > 0 && traffic.errors / traffic.requests >= 0.05}>
                  {traffic.requests ? percent(traffic.errors / traffic.requests) : "none"}
                </Tally>
                <Tally name="Changed provider">{traffic.failovers ? compact(traffic.failovers) : "none"}</Tally>
                <Tally name="First words after">
                  {traffic.requests ? duration(traffic.firstByteMillis / traffic.requests) : "none"}
                </Tally>
              </dl>
            </div>
          </div>
        )}
        {earlier.length > 0 && (
          <div>
            <h3 className="mb-2 font-bold">
              Passed over {earlier.length === 1 ? "once" : `${earlier.length} times`} before, in {health?.words}
            </h3>
            <div className="space-y-3">
              {earlier.map((entry) => (
                <BreakLine key={`${entry.model}-${entry.openedAt}`} entry={entry} now={now} />
              ))}
            </div>
          </div>
        )}
      </div>
    </li>
  );
}

/** How long people waited for the first words from this provider. */
function Waits({ health }: { health: Health }) {
  const { steps, pick } = health;
  const total = sumSteps(steps);
  const wait = typicalWait(steps);
  const shown = pick.at ?? pick.picked;
  const step = shown === undefined ? undefined : steps[shown];
  return (
    <div>
      <h3 className="mb-3 font-bold">Wait for the first words, {health.words}</h3>
      {wait ? (
        <div className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-x-10 gap-y-3 max-sm:grid-cols-1">
          <WaitStrip steps={steps} highest={health.slowest} pick={pick} />
          <dl className="flex gap-8 tabular-nums">
            <Tally name={step ? `Usual at ${timeOfDay(step.start)}` : "Usual"}>
              {step ? (step.firstByteP50Millis ? duration(step.firstByteP50Millis) : "none") : duration(wait.median)}
            </Tally>
            <Tally name="One in twenty over">
              {step ? (step.firstByteP95Millis ? duration(step.firstByteP95Millis) : "none") : duration(wait.slow)}
            </Tally>
            <Tally name="Calls">{count(step ? step.attempts : total.attempts)}</Tally>
          </dl>
        </div>
      ) : (
        <p className="text-muted-foreground">No call was answered here in this time, so there is nothing to measure.</p>
      )}
      {wait && (
        <p className="mt-2 text-sm text-muted-foreground">
          A dot is the usual wait in that stretch of time. The line above it reaches the wait that one call in twenty
          exceeded.
        </p>
      )}
    </div>
  );
}

function Fact({ name, children }: { name: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{name}</dt>
      <dd>{children}</dd>
    </>
  );
}

function Tally({ name, warn = false, children }: { name: string; warn?: boolean; children: ReactNode }) {
  return (
    <div>
      <dt className="text-sm text-muted-foreground">{name}</dt>
      <dd className={cn("text-xl leading-tight font-bold", warn && "text-warning")}>{children}</dd>
    </div>
  );
}

function PoolRow({ pool }: { pool: Pool }) {
  const share = pool.limit > 0 ? pool.used / pool.limit : 0;
  const reduced = pool.limit < pool.configuredLimit;
  const scale = Math.max(pool.limit, pool.configuredLimit, 1);
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 tabular-nums md:grid-cols-[12rem_minmax(0,1fr)_15rem]">
      <span className="truncate">{pool.model}</span>
      <div className="max-md:order-last max-md:col-span-2">
        {/* The bar ends at the limit in force, so a lowered limit is visibly shorter. */}
        <Meter
          label={`${pool.model} tokens per minute`}
          text={`${count(pool.used)} of ${count(pool.limit)}`}
          share={share}
          tone={share >= 0.8 ? "warning" : "calm"}
          length={pool.limit / scale}
          className="h-2.5"
        />
      </div>
      <span className="text-right md:text-left">
        {percent(share)} <span className="text-muted-foreground">of {compact(pool.limit)}</span>
      </span>
      {reduced && (
        <span className="order-last col-span-full text-sm text-warning md:col-start-2">
          Lowered from {compact(pool.configuredLimit)} after the provider said it was too busy.
        </span>
      )}
    </div>
  );
}
