"use client";

import { ScrollText } from "lucide-react";
import { More } from "@/components/more";
import { Empty, PageHeader, Panel, Result } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Moment, ShortId } from "@/components/values";
import { usePages } from "@/lib/api/hooks";
import type { AuditList } from "@/lib/api/types.gen";
import { useNow } from "@/lib/use-now";

export function AuditView() {
  const now = useNow();
  const pages = usePages<AuditList>("/api/v1/audit", ({ nextPage }) => (nextPage ? { page: nextPage } : undefined));
  return (
    <>
      <PageHeader title="Audit log" description="Every change an admin made: blocks, grants and shadow runs." />
      <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={12}>
        {(entries) =>
          entries.length ? (
            <Panel>
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead>Time</TableHead>
                    <TableHead>Admin</TableHead>
                    <TableHead>Action</TableHead>
                    <TableHead>Target</TableHead>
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
                        <Badge variant="secondary" className="font-mono">
                          {entry.action}
                        </Badge>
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
            </Panel>
          ) : (
            <Empty icon={ScrollText} title="No admin has changed anything yet">
              Blocks, grants and shadow runs are recorded here.
            </Empty>
          )
        }
      </Result>
    </>
  );
}
