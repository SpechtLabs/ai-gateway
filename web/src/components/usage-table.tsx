import Link from "next/link";
import type { ReactNode } from "react";
import { rowTarget } from "@/components/shortcuts";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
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
  barClass = () => "bg-foreground",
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
      <TableHeader>
        <TableRow>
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
            Failed
          </TableHead>
          <TableHead numeric className="max-sm:hidden">
            Tokens
          </TableHead>
          <TableHead
            numeric
            className="max-lg:hidden"
            title="The share of the input that was read from a cache, which costs about a tenth"
          >
            Reused input
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {totals.map((total) => (
          <TableRow key={total.key}>
            {/* A long name is cut on a phone, so that the cost beside it stays on the screen. */}
            <TableCell className="max-w-[55vw] truncate whitespace-nowrap sm:max-w-none">
              {href ? (
                <Link href={href(total)} {...rowTarget} className="font-semibold after:absolute after:inset-0">
                  {name(total)}
                </Link>
              ) : (
                name(total)
              )}
            </TableCell>
            <TableCell className="align-middle max-md:hidden">
              <div
                aria-hidden
                className={cn("h-2.5 min-w-0.5", barClass(total))}
                style={{ width: `${(total.costMicros / highest) * 100}%` }}
              />
            </TableCell>
            <TableCell numeric>
              <Money micros={total.costMicros} />
            </TableCell>
            <TableCell numeric className="text-muted-foreground max-sm:hidden">
              {percent(total.costMicros / all)}
            </TableCell>
            <TableCell numeric>{count(total.requests)}</TableCell>
            <TableCell numeric className={cn("max-sm:hidden", total.errors === 0 && "text-muted-foreground")}>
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
      </TableBody>
    </Table>
  );
}
