// Small pieces that show one value the same way everywhere.
import { TriangleAlert } from "lucide-react";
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
      <span className={small ? "text-ink-soft" : undefined}>
        {sign}
        {dollars}
      </span>
      <span className={small && micros > 0 ? undefined : "text-ink-soft"}>{cents}</span>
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
  if (rate === undefined) return <span className="text-ink-soft">no input</span>;
  return (
    <span
      className="inline-flex items-baseline gap-2"
      title={`${count(usage.cacheRead)} of ${count(inputTokens(usage))} input tokens came from a cache`}
    >
      <span className="hidden h-1 w-10 self-center overflow-hidden rounded-sm bg-track lg:block" aria-hidden>
        <span className="block h-full bg-ink-fill" style={{ width: `${rate * 100}%` }} />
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
      className={cn("mr-1.5 inline-block size-2 shrink-0 rounded-sm", backgroundClass[line.slot])}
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
  if (status < 400) return <span className="text-ink-soft">{status}</span>;
  return (
    <Badge variant="critical">
      <TriangleAlert aria-hidden />
      {status}
      {error ? ` ${error}` : ""}
    </Badge>
  );
}

/** IDs are long. The middle is the part that people can miss. */
export function ShortId({ id, className }: { id: string; className?: string }) {
  const colon = id.indexOf(":") + 1;
  const short = id.length - colon > 18 ? `${id.slice(0, colon + 8)}…${id.slice(-4)}` : id;
  return (
    <span title={id} className={cn("font-mono text-small whitespace-nowrap", className)}>
      {short}
    </span>
  );
}

export function UserName({ id, name }: { id: string; name?: string }) {
  return name ? <span title={id}>{name}</span> : <ShortId id={id} />;
}
