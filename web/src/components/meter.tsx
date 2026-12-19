import { cn } from "@/lib/utils";

const tones = {
  calm: { track: "bg-muted", fill: "bg-primary" },
  warning: { track: "bg-warning-wash", fill: "bg-warning-fill" },
  critical: { track: "bg-critical-wash", fill: "bg-critical-fill" },
};

/** How much of a limit is used. It stays neutral until that needs attention. */
export function Meter({
  label,
  text,
  share,
  tone,
  length = 1,
}: {
  label: string;
  text: string;
  /** Between 0 and 1. More is drawn as full. */
  share: number;
  tone: keyof typeof tones;
  /** Shortens the whole bar, for a limit that is lower than usual. */
  length?: number;
}) {
  const shown = Math.min(1, share);
  return (
    // biome-ignore lint/a11y/useSemanticElements: browsers draw <meter> in their own colors.
    <div
      role="meter"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(shown * 100)}
      aria-valuetext={text}
      className={cn("h-2 overflow-hidden rounded-full", tones[tone].track)}
      style={{ width: `${length * 100}%` }}
    >
      <div
        className={cn("h-full rounded-full transition-all", tones[tone].fill)}
        style={{ width: `${shown * 100}%` }}
      />
    </div>
  );
}
