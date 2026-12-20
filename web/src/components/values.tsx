// Small pieces that show one value the same way everywhere.

import { TriangleAlert } from "lucide-react";
import { CopyButton } from "@/components/copy";
import { Badge } from "@/components/ui/badge";
import type { Usage } from "@/lib/api/types.gen";
import { compact, count, duration, fullTime, moment, moneyParts, percent } from "@/lib/format";
import { backgroundClass, modelLine } from "@/lib/model-lines";
import { cacheHitRate, inputTokens, totalTokens } from "@/lib/usage";
import { cn } from "@/lib/utils";

/** The cents are quieter, so that a column of costs shows its large ones. */
export function Money({ micros, className }: { micros: number; className?: string }) {
  const { sign, dollars, cents } = moneyParts(micros);
  const small = dollars === "$0";
  return (
    <span className={cn("whitespace-nowrap", className)}>
      <span className={small ? "text-muted-foreground" : undefined}>
        {sign}
        {dollars}
      </span>
      <span className={small && micros > 0 ? undefined : "text-muted-foreground"}>{cents}</span>
    </span>
  );
}

export function Tokens({ usage }: { usage: Usage }) {
  const total = totalTokens(usage);
  return (
    <span title={`${count(inputTokens(usage))} in, ${count(usage.output)} out`}>{total ? compact(total) : "none"}</span>
  );
}

export function CacheHit({ usage }: { usage: Usage }) {
  const rate = cacheHitRate(usage);
  if (rate === undefined) return <span className="text-muted-foreground">no input</span>;
  return (
    <span
      className="inline-flex items-baseline gap-2"
      title={`${count(usage.cacheRead)} of ${count(inputTokens(usage))} input tokens were read from a cache, which costs about a tenth`}
    >
      <span className="hidden h-1.5 w-10 self-center bg-border lg:block" aria-hidden>
        <span className="block h-full bg-foreground" style={{ width: `${rate * 100}%` }} />
      </span>
      <span className="min-w-8 text-right">{percent(rate)}</span>
    </span>
  );
}

export function Moment({ time, now }: { time: string; now: number }) {
  return (
    <time dateTime={time} title={fullTime(time)} className="whitespace-nowrap">
      {moment(time, now)}
    </time>
  );
}

export function TimeSpan({ millis }: { millis: number }) {
  return <span className="whitespace-nowrap">{duration(millis)}</span>;
}

export function ModelSwatch({ model }: { model: string }) {
  const line = modelLine(model);
  return (
    <span
      aria-hidden
      title={line.label}
      className={cn("mr-2 inline-block size-2.5 shrink-0 rounded-full", backgroundClass[line.slot])}
    />
  );
}

export function ModelName({ model }: { model: string }) {
  return (
    <span className="whitespace-nowrap">
      <ModelSwatch model={model} />
      {model}
    </span>
  );
}

export function Status({ status, error }: { status: number; error?: string }) {
  if (status < 400) {
    return (
      <span className="text-muted-foreground" title={`Status ${status}`}>
        OK
      </span>
    );
  }
  return (
    <Badge variant="critical">
      <TriangleAlert aria-hidden />
      {status}
      {error ? ` ${error}` : ""}
    </Badge>
  );
}

/** The disc of a model's line, as large as a heading needs it. */
export function LineDisc({ model, className }: { model: string; className?: string }) {
  const line = modelLine(model);
  return (
    <span
      aria-hidden
      title={line.label}
      className={cn("inline-block shrink-0 rounded-full", backgroundClass[line.slot], className)}
    />
  );
}

/** IDs are long. The middle is the part that people can miss. */
export function ShortId({ id, className }: { id: string; className?: string }) {
  const colon = id.indexOf(":") + 1;
  const short = id.length - colon > 18 ? `${id.slice(0, colon + 8)}…${id.slice(-4)}` : id;
  return (
    <span title={id} className={cn("font-mono text-xs whitespace-nowrap", className)}>
      {short}
    </span>
  );
}

/**
 * An ID in full, on one line. Where the line is too short, the middle goes
 * and the end stays, because the end is what tells two IDs apart. The copy
 * button always gives the whole value.
 */
export function Id({ value, what, className }: { value: string; what?: string; className?: string }) {
  const tail = value.length > 12 ? value.slice(-6) : "";
  const head = tail ? value.slice(0, -6) : value;
  return (
    <span className={cn("inline-flex max-w-full min-w-0 items-center align-bottom", className)}>
      <span title={value} className="inline-flex min-w-0 font-mono text-sm whitespace-nowrap">
        <span className="truncate">{head}</span>
        <span className="shrink-0">{tail}</span>
      </span>
      {what && <CopyButton text={value} what={what} className="shrink-0" />}
    </span>
  );
}

export function UserName({ id, name }: { id: string; name?: string }) {
  return name ? <span title={id}>{name}</span> : <ShortId id={id} />;
}
