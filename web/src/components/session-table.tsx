import Link from "next/link";
import { rowTarget } from "@/components/shortcuts";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { CacheHit, ModelName, Moment, Money, TimeSpan, UserName } from "@/components/values";
import type { Session } from "@/lib/api/types.gen";
import { count } from "@/lib/format";
import { sessionHref } from "@/lib/navigation";

export function SessionTable({ sessions, now, showUser }: { sessions: Session[]; now: number; showUser: boolean }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Started</TableHead>
          {showUser && <TableHead>Person</TableHead>}
          <TableHead className="max-sm:hidden">With</TableHead>
          <TableHead>Models</TableHead>
          <TableHead numeric className="max-md:hidden">
            Requests
          </TableHead>
          <TableHead numeric className="max-md:hidden">
            Failed
          </TableHead>
          <TableHead numeric className="max-sm:hidden">
            Duration
          </TableHead>
          <TableHead
            numeric
            className="max-md:hidden"
            title="The share of the input that was read from a cache, which costs about a tenth"
          >
            Reused input
          </TableHead>
          <TableHead numeric>Cost</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {sessions.map((session) => (
          <TableRow key={session.id}>
            <TableCell>
              <Link
                href={sessionHref(session.id)}
                {...rowTarget}
                className="font-semibold after:absolute after:inset-0"
              >
                <Moment time={session.startedAt} now={now} />
              </Link>
            </TableCell>
            {showUser && (
              <TableCell className="max-w-44 truncate">
                <UserName id={session.user} name={session.userName} />
              </TableCell>
            )}
            <TableCell className="whitespace-nowrap max-sm:hidden">{session.client ?? "unknown"}</TableCell>
            <TableCell>
              <span className="flex flex-wrap gap-x-3">
                {session.models.map((model) => (
                  <ModelName key={model} model={model} />
                ))}
              </span>
            </TableCell>
            <TableCell numeric className="max-md:hidden">
              {count(session.requests)}
            </TableCell>
            <TableCell numeric className="max-md:hidden">
              {session.errors ? (
                <Badge variant="critical">{count(session.errors)}</Badge>
              ) : (
                <span className="text-muted-foreground">0</span>
              )}
            </TableCell>
            <TableCell numeric className="max-sm:hidden">
              <TimeSpan millis={Date.parse(session.endedAt) - Date.parse(session.startedAt)} />
            </TableCell>
            <TableCell numeric className="max-md:hidden">
              <CacheHit usage={session.usage} />
            </TableCell>
            <TableCell numeric>
              <Money micros={session.costMicros} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
