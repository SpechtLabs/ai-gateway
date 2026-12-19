import { Check, type Cpu, Laptop, TriangleAlert, Waypoints } from "lucide-react";
import type { ReactNode } from "react";
import { Meter } from "@/components/meter";
import type { ModelRoute } from "@/lib/api/types.gen";
import { compact, duration, percent } from "@/lib/format";
import { cn } from "@/lib/utils";

/**
 * The way of a request: from a program, through the gateway, to the providers
 * in the order they are tried. The first provider is on the line. The others
 * hang below it, because a request only gets there when the one before fails
 * or is full.
 */
export function RouteRail({
  route,
  now,
  client = "Your program",
}: {
  route: ModelRoute[];
  now: number;
  client?: string;
}) {
  const first = route[0];
  // A skipped provider is passed over, so the next one carries the requests.
  const inUse = route.findIndex(({ skippedUntil }) => !skippedUntil || Date.parse(skippedUntil) <= now);
  return (
    <div className="flex flex-col gap-3 lg:flex-row lg:items-start lg:gap-0">
      <Stop icon={Laptop} title={client} detail="signs in with your account" />
      <Link />
      <Stop icon={Waypoints} title="AI gateway" detail="checks access, budget and policy" strong />
      <Link />
      <ol className="flex min-w-0 flex-1 flex-col gap-2">
        {route.map((step, index) => (
          <Step
            key={`${step.upstream}-${step.modelId ?? index}`}
            step={step}
            position={index + 1}
            only={route.length === 1}
            active={index === inUse}
            now={now}
          />
        ))}
        {!first && (
          <li className="rounded-lg border border-dashed p-3 text-muted-foreground">No provider serves this model.</li>
        )}
      </ol>
    </div>
  );
}

function Stop({
  icon: Icon,
  title,
  detail,
  strong = false,
}: {
  icon: typeof Cpu;
  title: string;
  detail: string;
  strong?: boolean;
}) {
  return (
    <div
      className={cn(
        "flex shrink-0 items-center gap-3 rounded-lg border p-3 lg:w-52",
        strong ? "border-transparent bg-sidebar text-sidebar-foreground" : "bg-card",
      )}
    >
      <span
        className={cn(
          "flex size-8 shrink-0 items-center justify-center rounded-md",
          strong ? "bg-sidebar-primary text-sidebar-primary-foreground" : "bg-muted",
        )}
      >
        <Icon aria-hidden className="size-4" />
      </span>
      <span className="min-w-0 leading-tight">
        <span className="block truncate font-medium">{title}</span>
        <span className={cn("block text-xs", strong ? "text-sidebar-foreground/65" : "text-muted-foreground")}>
          {detail}
        </span>
      </span>
    </div>
  );
}

/** The line between two stops. It runs down on a phone. */
function Link() {
  return (
    <div aria-hidden className="relative flex shrink-0 items-center justify-center max-lg:h-4 lg:mt-7 lg:w-14">
      <span className="bg-foreground/25 max-lg:h-full max-lg:w-px lg:h-px lg:w-full" />
    </div>
  );
}

function Step({
  step,
  position,
  only,
  active,
  now,
}: {
  step: ModelRoute;
  position: number;
  only: boolean;
  active: boolean;
  now: number;
}) {
  const skipped = step.skippedUntil !== undefined && Date.parse(step.skippedUntil) > now;
  const share = step.pool && step.pool.limit > 0 ? step.pool.used / step.pool.limit : undefined;
  return (
    <li
      className={cn(
        "rounded-lg border bg-card p-3",
        skipped && "border-warning-fill/60 bg-warning-wash/40",
        position > 1 && "lg:ml-6",
      )}
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        {!only && (
          <span
            className="flex size-5 items-center justify-center rounded-full bg-muted text-xs font-medium tabular-nums"
            title={position === 1 ? "Tried first" : "Tried when the one before fails or is full"}
          >
            {position}
          </span>
        )}
        <span className="font-medium">{step.upstream}</span>
        <span className="text-muted-foreground">
          {step.type}, {step.residency} residency
        </span>
        <span className="ml-auto">
          {skipped ? (
            <Tag tone="warning" icon={TriangleAlert}>
              Skipped for {duration(Date.parse(step.skippedUntil ?? "") - now)}
            </Tag>
          ) : (
            <Tag tone="good" icon={Check}>
              {active ? "In use" : "Standing by"}
            </Tag>
          )}
        </span>
      </div>
      <dl className="mt-2 flex flex-wrap gap-x-6 gap-y-1 text-xs">
        <Detail name="Keeps prompts">{step.retention || "unknown"}</Detail>
        {step.formats?.length ? <Detail name="Speaks">{step.formats.join(", ")}</Detail> : null}
        {step.modelId && (
          <Detail name="Runs as">
            <span className="font-mono">{step.modelId}</span>
          </Detail>
        )}
      </dl>
      {step.pool && share !== undefined && (
        <div className="mt-2 grid grid-cols-[minmax(0,1fr)_auto] items-center gap-3 text-xs tabular-nums">
          <Meter
            label={`Quota of ${step.upstream}`}
            text={`${compact(step.pool.used)} of ${compact(step.pool.limit)} tokens a minute`}
            share={share}
            tone={share >= 0.8 ? "warning" : "calm"}
          />
          <span className="text-muted-foreground">
            {percent(share)} of {compact(step.pool.limit)} tokens a minute
          </span>
        </div>
      )}
    </li>
  );
}

function Detail({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div className="flex gap-1.5">
      <dt className="text-muted-foreground">{name}</dt>
      <dd>{children}</dd>
    </div>
  );
}

function Tag({ tone, icon: Icon, children }: { tone: "good" | "warning"; icon: typeof Cpu; children: ReactNode }) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 text-xs font-medium",
        tone === "good" ? "text-good" : "text-warning",
      )}
    >
      <Icon aria-hidden className="size-3.5" />
      {children}
    </span>
  );
}
