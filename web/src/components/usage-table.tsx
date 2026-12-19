import Link from "next/link";
import type { ReactNode } from "react";
import { rowTarget } from "@/components/shortcuts";
import { Table, TableCell, TableHead, TableRow } from "@/components/ui/table";
import { CacheHit, Money, Tokens } from "@/components/values";
import { count, percent } from "@/lib/format";
import { costOf, type Total } from "@/lib/usage";
import { cn } from "@/lib/utils";

/** Totals with a bar each, most expensive first. */
export function UsageTable({
  label,
  totals,
  name,
  href,
  barClass = () => "bg-ink-fill",
  allMicros,
}: {
  label: string;
  totals: Total[];
  name: (total: Total) => ReactNode;
  href?: (total: Total) => string;
  barClass?: (total: Total) => string;
  /** What everything cost, when `totals` is only a part of it. */
  allMicros?: number;
}) {
  const highest = Math.max(1, ...totals.map((total) => total.costMicros));
  const all = (allMicros ?? costOf(totals)) || 1;
  return (
    <Table>
      <thead>
        <tr>
          <TableHead>{label}</TableHead>
          <TableHead className="w-2/5 max-md:hidden">
            <span className="sr-only">Cost as a bar</span>
          </TableHead>
          <TableHead numeric>Cost</TableHead>
          <TableHead numeric className="max-sm:hidden">
            Share
          </TableHead>
          <TableHead numeric>Requests</TableHead>
          <TableHead numeric className="max-sm:hidden">
            Errors
          </TableHead>
          <TableHead numeric className="max-sm:hidden">
            Tokens
          </TableHead>
          <TableHead numeric className="max-lg:hidden">
            Cache hits
          </TableHead>
        </tr>
      </thead>
      <tbody>
        {totals.map((total) => (
          <TableRow key={total.key}>
            <TableCell className="whitespace-nowrap">
              {href ? (
                <Link href={href(total)} {...rowTarget} className="after:absolute after:inset-0">
                  {name(total)}
                </Link>
              ) : (
                name(total)
              )}
            </TableCell>
            <TableCell className="align-middle max-md:hidden">
              <div
                aria-hidden
                className={cn("h-2 min-w-px rounded-r-sm", barClass(total))}
                style={{ width: `${(total.costMicros / highest) * 100}%` }}
              />
            </TableCell>
            <TableCell numeric>
              <Money micros={total.costMicros} />
            </TableCell>
            <TableCell numeric className="text-ink-soft max-sm:hidden">
              {percent(total.costMicros / all)}
            </TableCell>
            <TableCell numeric>{count(total.requests)}</TableCell>
            <TableCell numeric className={cn("max-sm:hidden", total.errors === 0 && "text-ink-soft")}>
              {count(total.errors)}
            </TableCell>
            <TableCell numeric className="max-sm:hidden">
              <Tokens usage={total.usage} />
            </TableCell>
            <TableCell numeric className="max-lg:hidden">
              <CacheHit usage={total.usage} />
            </TableCell>
          </TableRow>
        ))}
      </tbody>
    </Table>
  );
}
