"use client";

import { TriangleAlert } from "lucide-react";
import { Meter } from "@/components/meter";
import { Empty, PageHeader, Result } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Moment } from "@/components/values";
import { useApi } from "@/lib/api/hooks";
import type { Pool, Upstream, UpstreamList } from "@/lib/api/types.gen";
import { compact, count, duration, percent } from "@/lib/format";
import { useNow } from "@/lib/use-now";

const refresh = 10_000;

export function UpstreamsView() {
  const now = useNow(refresh);
  const upstreams = useApi<UpstreamList>("/api/v1/upstreams", refresh);
  return (
    <>
      <PageHeader title="Upstreams">
        <span className="text-ink-soft">Updated every {refresh / 1_000} seconds</span>
      </PageHeader>
      <Result from={upstreams} rows={8}>
        {({ items }) =>
          items.length ? (
            <ul className="divide-y divide-line border-y border-line">
              {items.map((upstream) => (
                <UpstreamRow key={upstream.name} upstream={upstream} now={now} />
              ))}
            </ul>
          ) : (
            <Empty title="No upstreams">Add one under upstreams in the config and deploy it.</Empty>
          )
        }
      </Result>
    </>
  );
}

function UpstreamRow({ upstream, now }: { upstream: Upstream; now: number }) {
  const skipped = upstream.skipped?.filter(({ until }) => Date.parse(until) > now) ?? [];
  return (
    <li className="grid gap-x-8 gap-y-3 py-3 lg:grid-cols-[22rem_minmax(0,1fr)]">
      <div>
        <h2 className="font-semibold">{upstream.name}</h2>
        <p className="text-ink-soft">
          {upstream.type}, {upstream.residency} residency
        </p>
        <p className="mt-1">Keeps: {upstream.retention || "unknown"}</p>
        <p className="text-ink-soft">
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
            <span className="text-ink-soft">after errors, tried again in {duration(Date.parse(until) - now)}</span>
          </p>
        ))}
        {upstream.pools?.map((pool) => (
          <PoolRow key={pool.model} pool={pool} />
        ))}
        {skipped.length === 0 && !upstream.pools?.length && (
          <p className="text-ink-soft">No errors, and no quota is counted here.</p>
        )}
      </div>
    </li>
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
        <span className="text-ink-soft">
          of {compact(pool.limit)} a minute
          {reduced && (
            <span className="block text-warning">lowered from {compact(pool.configuredLimit)} after a 429</span>
          )}
        </span>
      </span>
    </div>
  );
}
