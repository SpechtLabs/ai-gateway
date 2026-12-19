import { cn } from "@/lib/utils";

export interface Bucket {
  label: string;
  value: number;
  /** The part of the value that went wrong. */
  bad: number;
}

/** Requests per hour as small bars. Failed ones sit on top in red. */
export function Sparkline({ buckets, label, className }: { buckets: Bucket[]; label: string; className?: string }) {
  const highest = Math.max(1, ...buckets.map(({ value }) => value));
  const width = 100 / buckets.length;
  return (
    <svg
      role="img"
      aria-label={label}
      viewBox="0 0 100 28"
      preserveAspectRatio="none"
      className={cn("h-7 w-full", className)}
    >
      {buckets.map(({ label: hour, value, bad }, index) => {
        const tall = (value / highest) * 26;
        const badTall = (bad / highest) * 26;
        return (
          <g key={hour}>
            <title>{`${hour}: ${value} requests${bad ? `, ${bad} failed` : ""}`}</title>
            <rect x={index * width} y={0} width={width} height={28} className="fill-transparent" />
            <rect
              x={index * width + width * 0.15}
              y={28 - Math.max(tall, value ? 1 : 0.4)}
              width={width * 0.7}
              height={Math.max(tall, value ? 1 : 0.4)}
              className={value ? "fill-primary/70" : "fill-muted-foreground/30"}
            />
            {bad > 0 && (
              <rect
                x={index * width + width * 0.15}
                y={28 - tall}
                width={width * 0.7}
                height={Math.max(badTall, 1.5)}
                className="fill-critical-fill"
              />
            )}
          </g>
        );
      })}
    </svg>
  );
}
