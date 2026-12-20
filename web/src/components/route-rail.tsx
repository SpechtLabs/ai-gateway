import { Check, TriangleAlert } from "lucide-react";
import { Meter } from "@/components/meter";
import { Badge } from "@/components/ui/badge";
import type { ModelRoute } from "@/lib/api/types.gen";
import { compact, duration, percent } from "@/lib/format";
import { backgroundClass, modelLine } from "@/lib/model-lines";
import { cn } from "@/lib/utils";

/**
 * The way of a request, drawn like the map of a transit line in the color of
 * the model's line: from a program, through the gateway, to the providers in
 * the order they are tried. The first provider is on the line. The others
 * hang below it, because a request only gets there when the one before fails
 * or is full.
 */
export function RouteRail({
  route,
  now,
  model,
  client = "Your program",
}: {
  route: ModelRoute[];
  now: number;
  /** Its line gives the map its color. */
  model: string;
  client?: string;
}) {
  const line = backgroundClass[modelLine(model).slot];
  // A skipped provider is passed over, so the next one carries the requests.
  const inUse = route.findIndex(({ skippedUntil }) => !skippedUntil || Date.parse(skippedUntil) <= now);
  return (
    <div className="lg:grid lg:grid-cols-[14rem_17rem_minmax(0,1fr)]">
      <Stop line={line} title={client} detail="signs in with your account" />
      <Stop line={line} title="AI gateway" detail="checks who you are, your budget and the rules" />
      <ol>
        {route.map((step, index) => (
          <Step
            key={`${step.upstream}-${step.modelId ?? index}`}
            step={step}
            line={line}
            position={index + 1}
            only={route.length === 1}
            last={index === route.length - 1}
            active={index === inUse}
            now={now}
          />
        ))}
        {route.length === 0 && (
          <li className="relative pl-10">
            <Disc className="border-dashed border-input" />
            <p className="font-bold">No provider runs this model</p>
            <p className="text-muted-foreground">Requests to it fail until an operator adds one.</p>
          </li>
        )}
      </ol>
    </div>
  );
}

/** A station: a white disc with a black rim, as on a line map. */
function Disc({ className }: { className?: string }) {
  return (
    <span
      aria-hidden
      className={cn(
        "absolute top-0 left-0 size-6 rounded-full border-[5px] border-foreground bg-background",
        className,
      )}
    />
  );
}

/** The line runs down on a phone and across on a wide screen. */
function Stop({ line, title, detail }: { line: string; title: string; detail: string }) {
  return (
    <div className="relative pb-6 pl-10 lg:pt-9 lg:pr-8 lg:pb-0 lg:pl-0">
      <span
        aria-hidden
        className={cn(
          "absolute max-lg:top-0 max-lg:bottom-0 max-lg:left-[9px] max-lg:w-1.5 lg:top-[9px] lg:right-0 lg:left-0 lg:h-1.5",
          line,
        )}
      />
      <Disc />
      <p className="leading-tight font-bold">{title}</p>
      <p className="text-muted-foreground">{detail}</p>
    </div>
  );
}

function Step({
  step,
  line,
  position,
  only,
  last,
  active,
  now,
}: {
  step: ModelRoute;
  line: string;
  position: number;
  only: boolean;
  last: boolean;
  active: boolean;
  now: number;
}) {
  const skipped = step.skippedUntil !== undefined && Date.parse(step.skippedUntil) > now;
  const share = step.pool && step.pool.limit > 0 ? step.pool.used / step.pool.limit : undefined;
  const facts = [
    `${step.type}, ${step.residency} residency`,
    `keeps prompts: ${step.retention || "unknown"}`,
    step.formats?.length ? `speaks ${step.formats.join(" and ")}` : "",
  ].filter(Boolean);
  return (
    <li className={cn("relative pl-10", !last && "pb-7")}>
      {!last && <span aria-hidden className={cn("absolute top-0 bottom-0 left-[9px] w-1.5", line)} />}
      <Disc
        className={cn(
          active && "bg-foreground",
          skipped && "border-warning-fill",
          !active && !skipped && "border-input",
        )}
      />
      <p className="flex flex-wrap items-baseline gap-x-3 leading-tight">
        <span className="font-bold">
          {!only && (
            <span title={position === 1 ? "Tried first" : "Tried when the one before fails or is full"}>
              {position}.{" "}
            </span>
          )}
          {step.upstream}
        </span>
        {skipped ? (
          <Badge variant="warning">
            <TriangleAlert aria-hidden />
            Skipped for {duration(Date.parse(step.skippedUntil ?? "") - now)} after errors
          </Badge>
        ) : active ? (
          <Badge variant="good">
            <Check aria-hidden />
            In use
          </Badge>
        ) : (
          <Badge variant="quiet">Standing by</Badge>
        )}
      </p>
      <p className="text-muted-foreground">
        {facts.join(", ")}
        {step.modelId && (
          <>
            , runs as <code className="font-mono text-sm text-foreground">{step.modelId}</code>
          </>
        )}
      </p>
      {step.pool && share !== undefined && (
        <div className="mt-2 grid max-w-xl grid-cols-[minmax(0,1fr)_auto] items-center gap-3 text-sm tabular-nums">
          <Meter
            label={`Quota of ${step.upstream}`}
            text={`${compact(step.pool.used)} of ${compact(step.pool.limit)} tokens a minute`}
            share={share}
            tone={share >= 0.8 ? "warning" : "calm"}
            className="h-2"
          />
          <span className="text-muted-foreground">
            {percent(share)} of {compact(step.pool.limit)} tokens a minute
          </span>
        </div>
      )}
    </li>
  );
}
