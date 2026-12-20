"use client";

import { More } from "@/components/more";
import { Empty, PageHeader, Result } from "@/components/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Moment, ShortId } from "@/components/values";
import { usePages } from "@/lib/api/hooks";
import type { AuditList } from "@/lib/api/types.gen";
import { useNow } from "@/lib/use-now";

/** The actions the gateway records, in words. An unknown one is shown as it is. */
const actions: Record<string, string> = {
  "user.block": "Blocked a person",
  "user.unblock": "Unblocked a person",
  "grant.create": "Gave a grant",
  "grant.delete": "Took back a grant",
  "shadow.start": "Started a shadow run",
  "shadow.stop": "Stopped a shadow run",
};

export function AuditView() {
  const now = useNow();
  const pages = usePages<AuditList>("/api/v1/audit", ({ nextPage }) => (nextPage ? { page: nextPage } : undefined));
  return (
    <>
      <PageHeader title="Audit log" description="Every change an admin made: blocks, grants and shadow runs." />
      <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={12}>
        {(entries) =>
          entries.length ? (
            <div>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>When</TableHead>
                    <TableHead>Who</TableHead>
                    <TableHead>Did what</TableHead>
                    <TableHead>To</TableHead>
                    <TableHead>Details</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {entries.map((entry) => (
                    <TableRow key={`${entry.at} ${entry.action} ${entry.target}`}>
                      <TableCell>
                        <Moment time={entry.at} now={now} />
                      </TableCell>
                      <TableCell>
                        <ShortId id={entry.actor} />
                      </TableCell>
                      <TableCell className="whitespace-nowrap">
                        <span className="font-semibold" title={entry.action}>
                          {actions[entry.action] ?? entry.action}
                        </span>
                      </TableCell>
                      <TableCell>
                        <ShortId id={entry.target} />
                      </TableCell>
                      <TableCell className="min-w-64">
                        {Object.entries(entry.details ?? {})
                          .sort(([left], [right]) => left.localeCompare(right))
                          .map(([name, value]) => (
                            <span key={name} className="mr-4">
                              <span className="text-muted-foreground">{name}</span> {value}
                            </span>
                          ))}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <More pages={pages} />
            </div>
          ) : (
            <Empty title="No admin has changed anything yet">
              Blocks, grants and shadow runs are written down here as they happen.
            </Empty>
          )
        }
      </Result>
    </>
  );
}
