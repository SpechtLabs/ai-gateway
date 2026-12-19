import type { Usage } from "@/lib/api/types.gen";
import { compact, count, percent } from "@/lib/format";
import { totalTokens } from "@/lib/usage";
import { cn } from "@/lib/utils";

// From cheap to expensive, as steps of one gray, because they are an order.
const parts: { field: keyof Usage; label: string; className: string }[] = [
  { field: "cacheRead", label: "Cache read", className: "bg-foreground/30" },
  { field: "input", label: "New input", className: "bg-muted-foreground" },
  { field: "cacheWrite", label: "Cache write", className: "bg-foreground/70" },
  { field: "cacheWrite1h", label: "Cache write, 1 hour", className: "bg-foreground/70" },
  { field: "output", label: "Output", className: "bg-foreground" },
];

/** What the tokens of a session were. */
export function TokenMix({ usage }: { usage: Usage }) {
  const total = totalTokens(usage);
  if (total === 0) return null;
  const present = parts.filter(({ field }) => usage[field] > 0);
  return (
    <div>
      <div aria-hidden className="flex h-2 gap-0.5 overflow-hidden rounded-xs">
        {present.map(({ field, className }) => (
          <span
            key={field}
            className={cn("min-w-0.5", className)}
            style={{ width: `${(usage[field] / total) * 100}%` }}
          />
        ))}
      </div>
      <dl className="mt-1.5 flex flex-wrap gap-x-6 gap-y-0.5">
        {present.map(({ field, label, className }) => (
          <div key={field} className="flex items-center gap-1.5" title={`${count(usage[field])} tokens`}>
            <span aria-hidden className={cn("size-2 rounded-xs", className)} />
            <dt className="text-muted-foreground">{label}</dt>
            <dd className="tabular-nums">
              {compact(usage[field])} <span className="text-muted-foreground">{percent(usage[field] / total)}</span>
            </dd>
          </div>
        ))}
      </dl>
    </div>
  );
}
