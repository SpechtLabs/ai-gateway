import { cn } from "@/lib/utils";

const fills = {
  calm: "bg-foreground",
  warning: "bg-warning-fill",
  critical: "bg-critical-fill",
};

/**
 * How much of a limit is used, drawn like the gauge of a tank: a track with
 * square ends, filled from the left. `ahead` adds what the next days will
 * take at the present pace, in stripes.
 */
export function Meter({
  label,
  text,
  share,
  tone,
  ahead = 0,
  length = 1,
  className,
}: {
  label: string;
  text: string;
  /** Between 0 and 1. More is drawn as full. */
  share: number;
  tone: keyof typeof fills;
  /** A share of the limit that isn't spent yet but will be. */
  ahead?: number;
  /** Shortens the whole bar, for a limit that is lower than usual. */
  length?: number;
  className?: string;
}) {
  const shown = Math.min(1, Math.max(0, share));
  const coming = Math.min(1 - shown, Math.max(0, ahead));
  return (
    // biome-ignore lint/a11y/useSemanticElements: browsers draw <meter> in their own colors.
    <div
      role="meter"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(shown * 100)}
      aria-valuetext={text}
      className={cn("flex h-3 bg-muted", className)}
      style={{ width: `${length * 100}%` }}
    >
      <div className={cn("h-full min-w-0.5", fills[tone])} style={{ width: `${shown * 100}%` }} />
      {coming > 0 && <div className="hatched h-full opacity-50" style={{ width: `${coming * 100}%` }} />}
    </div>
  );
}
