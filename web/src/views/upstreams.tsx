"use client";

import { CircleCheck, Server, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { Meter } from "@/components/meter";
import { type Bucket, Sparkline } from "@/components/sparkline";
import { Empty, PageHeader, Result } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { Moment } from "@/components/values";
import { withParams } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { Pool, Upstream, UpstreamList, UsageSummary, UsageSummaryRow } from "@/lib/api/types.gen";
import { compact, count, duration, percent, timeOfDay } from "@/lib/format";
import { useNow } from "@/lib/use-now";
import { cn } from "@/lib/utils";

const refresh = 10_000;
const hour = 3_600_000;
const hours = 24;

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
  return (
    <>
      <PageHeader
        title="Upstreams"
        description={`Health and quota of the providers. Updated every ${refresh / 1_000} seconds.`}
      />
      <Result from={upstreams} rows={8}>
        {({ items }) =>
          items.length ? (
            <ul className="grid gap-4">
              {items.map((upstream) => (
                <UpstreamRow
                  key={upstream.name}
                  upstream={upstream}
                  now={now}
                  traffic={trafficOf(traffic.data?.items ?? [], upstream.name, end)}
                />
              ))}
            </ul>
          ) : (
            <Empty icon={Server} title="No upstreams">
              Add one under upstreams in the config and deploy it.
            </Empty>
          )
        }
      </Result>
    </>
  );
}

interface Traffic {
  buckets: Bucket[];
  requests: number;
  errors: number;
  firstByteMillis: number;
}

/** The last day of one provider, hour by hour. Hours without requests stay in as gaps. */
function trafficOf(rows: UsageSummaryRow[], upstream: string, end: number): Traffic {
  const byHour = new Map(
    rows.filter(({ key }) => key.upstream === upstream).map((row) => [Date.parse(row.key.hour), row]),
  );
  const traffic: Traffic = { buckets: [], requests: 0, errors: 0, firstByteMillis: 0 };
  for (let at = end - hours * hour; at < end; at += hour) {
    const row = byHour.get(at);
    traffic.buckets.push({ label: timeOfDay(at), value: row?.requests ?? 0, bad: row?.errors ?? 0 });
    traffic.requests += row?.requests ?? 0;
    traffic.errors += row?.errors ?? 0;
    traffic.firstByteMillis += row?.firstByteMillis ?? 0;
  }
  return traffic;
}

function UpstreamRow({ upstream, now, traffic }: { upstream: Upstream; now: number; traffic: Traffic }) {
  const skipped = upstream.skipped?.filter(({ until }) => Date.parse(until) > now) ?? [];
  return (
    <li>
      <Card size="sm">
        <CardContent className="grid gap-x-8 gap-y-3 lg:grid-cols-[22rem_minmax(0,1fr)]">
          <div>
            <div className="flex items-center gap-2">
              <h2 className="font-medium">{upstream.name}</h2>
              {skipped.length > 0 ? (
                <Badge variant="warning">
                  <TriangleAlert aria-hidden />
                  Degraded
                </Badge>
              ) : (
                <Badge variant="good">
                  <CircleCheck aria-hidden />
                  Healthy
                </Badge>
              )}
            </div>
            <p className="text-muted-foreground">
              {upstream.type}, {upstream.residency} residency
            </p>
            <p className="mt-1">Keeps: {upstream.retention || "unknown"}</p>
            <p className="text-muted-foreground">
              {upstream.provenAt ? (
                <>
                  {upstream.provenBy ? `${upstream.provenBy}, ` : "Last answered "}
                  <Moment time={upstream.provenAt} now={now} />
                </>
              ) : (
                "Hasn't answered yet, so nothing is proven"
              )}
            </p>
          </div>
          <div className="min-w-0 space-y-2">
            {skipped.map(({ model, until }) => (
              <p key={model} className="flex flex-wrap items-center gap-2">
                <Badge variant="warning">
                  <TriangleAlert aria-hidden />
                  Skipped
                </Badge>
                <span>{model}</span>
                <span className="text-muted-foreground">
                  after errors, tried again in {duration(Date.parse(until) - now)}
                </span>
              </p>
            ))}
            {upstream.pools?.map((pool) => (
              <PoolRow key={pool.model} pool={pool} />
            ))}
            {skipped.length === 0 && !upstream.pools?.length && (
              <p className="text-muted-foreground">No errors, and no quota is counted here.</p>
            )}
            <div className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-x-6 gap-y-1 border-t pt-3 max-sm:grid-cols-1">
              <div>
                <p className="mb-1 text-xs text-muted-foreground">Requests an hour, last {hours} hours</p>
                <Sparkline buckets={traffic.buckets} label={`Requests to ${upstream.name} by hour`} />
              </div>
              <dl className="flex gap-6 tabular-nums">
                <Figure name="Requests">{compact(traffic.requests)}</Figure>
                <Figure name="Failed" warn={traffic.requests > 0 && traffic.errors / traffic.requests >= 0.05}>
                  {traffic.requests ? percent(traffic.errors / traffic.requests) : "n/a"}
                </Figure>
                <Figure name="First byte">
                  {traffic.requests ? duration(traffic.firstByteMillis / traffic.requests) : "n/a"}
                </Figure>
              </dl>
            </div>
          </div>
        </CardContent>
      </Card>
    </li>
  );
}

function Figure({ name, warn = false, children }: { name: string; warn?: boolean; children: ReactNode }) {
  return (
    <div>
      <dt className="text-xs text-muted-foreground">{name}</dt>
      <dd className={cn("font-display text-lg font-semibold", warn && "text-warning")}>{children}</dd>
    </div>
  );
}

function PoolRow({ pool }: { pool: Pool }) {
  const share = pool.limit > 0 ? pool.used / pool.limit : 0;
  const reduced = pool.limit < pool.configuredLimit;
  const scale = Math.max(pool.limit, pool.configuredLimit, 1);
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-0.5 tabular-nums md:grid-cols-[11rem_minmax(0,1fr)_14rem]">
      <span className="truncate">{pool.model}</span>
      <div className="max-md:order-last max-md:col-span-2">
        {/* The bar ends at the limit in force, so a lowered limit is visibly shorter. */}
        <Meter
          label={`${pool.model} tokens per minute`}
          text={`${count(pool.used)} of ${count(pool.limit)}`}
          share={share}
          tone={share >= 0.8 ? "warning" : "calm"}
          length={pool.limit / scale}
        />
      </div>
      <span>
        {percent(share)}{" "}
        <span className="text-muted-foreground">
          of {compact(pool.limit)} a minute
          {reduced && (
            <span className="block text-warning">lowered from {compact(pool.configuredLimit)} after a 429</span>
          )}
        </span>
      </span>
    </div>
  );
}
