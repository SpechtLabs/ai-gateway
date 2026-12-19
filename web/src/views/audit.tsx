"use client";

import { More } from "@/components/more";
import { Empty, PageHeader, Result } from "@/components/states";
import { Table, TableCell, TableHead, TableRow } from "@/components/ui/table";
import { Moment, ShortId } from "@/components/values";
import { usePages } from "@/lib/api/hooks";
import type { AuditList } from "@/lib/api/types.gen";
import { useNow } from "@/lib/use-now";

export function AuditView() {
  const now = useNow();
  const pages = usePages<AuditList>("/api/v1/audit", ({ nextPage }) => (nextPage ? { page: nextPage } : undefined));
  return (
    <>
      <PageHeader title="Audit log" />
      <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={12}>
        {(entries) =>
          entries.length ? (
            <>
              <Table>
                <thead>
                  <tr>
                    <TableHead>Time</TableHead>
                    <TableHead>Admin</TableHead>
                    <TableHead>Action</TableHead>
                    <TableHead>Target</TableHead>
                    <TableHead>Details</TableHead>
                  </tr>
                </thead>
                <tbody>
                  {entries.map((entry) => (
                    <TableRow key={`${entry.at} ${entry.action} ${entry.target}`}>
                      <TableCell>
                        <Moment time={entry.at} now={now} />
                      </TableCell>
                      <TableCell>
                        <ShortId id={entry.actor} />
                      </TableCell>
                      <TableCell className="whitespace-nowrap">{entry.action}</TableCell>
                      <TableCell>
                        <ShortId id={entry.target} />
                      </TableCell>
                      <TableCell className="min-w-64">
                        {Object.entries(entry.details ?? {})
                          .sort(([left], [right]) => left.localeCompare(right))
                          .map(([name, value]) => (
                            <span key={name} className="mr-4">
                              <span className="text-ink-soft">{name}</span> {value}
                            </span>
                          ))}
                      </TableCell>
                    </TableRow>
                  ))}
                </tbody>
              </Table>
              <More pages={pages} />
            </>
          ) : (
            <Empty title="No admin has changed anything yet">Blocks, grants and shadow runs are recorded here.</Empty>
          )
        }
      </Result>
    </>
  );
}
