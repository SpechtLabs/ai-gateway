"use client";

import Link from "next/link";
import { ActionDialog } from "@/components/action-dialog";
import { useMe } from "@/components/session-context";
import { rowTarget } from "@/components/shortcuts";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Moment, Money, ShortId } from "@/components/values";
import { mutate } from "@/lib/api/client";
import type { Grant } from "@/lib/api/types.gen";
import { money } from "@/lib/format";
import { userHref } from "@/lib/navigation";

export function GrantTable({
  grants,
  now,
  showUser = false,
  onChange,
}: {
  grants: Grant[];
  now: number;
  showUser?: boolean;
  onChange: () => void;
}) {
  const { isAdmin } = useMe();
  return (
    <Table>
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          {showUser && <TableHead>User</TableHead>}
          <TableHead>Budget</TableHead>
          <TableHead numeric>Amount</TableHead>
          <TableHead>Reason</TableHead>
          <TableHead className="max-md:hidden">Given by</TableHead>
          <TableHead className="max-md:hidden">Given</TableHead>
          <TableHead>Ends</TableHead>
          {isAdmin && (
            <TableHead>
              <span className="sr-only">Actions</span>
            </TableHead>
          )}
        </TableRow>
      </TableHeader>
      <TableBody>
        {grants.map((grant) => (
          <TableRow key={grant.id}>
            {showUser && (
              <TableCell>
                <Link href={userHref(grant.user)} {...rowTarget} className="after:absolute after:inset-0">
                  <ShortId id={grant.user} />
                </Link>
              </TableCell>
            )}
            <TableCell className="whitespace-nowrap">{grant.budget}</TableCell>
            <TableCell numeric>
              <Money micros={grant.amountMicros} />
            </TableCell>
            <TableCell className="min-w-40">{grant.reason}</TableCell>
            <TableCell className="max-md:hidden">
              <ShortId id={grant.createdBy} className="text-muted-foreground" />
            </TableCell>
            <TableCell className="max-md:hidden">
              <Moment time={grant.createdAt} now={now} />
            </TableCell>
            <TableCell>
              <Moment time={grant.expiresAt} now={now} />
            </TableCell>
            {isAdmin && (
              <TableCell className="text-right">
                <ActionDialog
                  trigger="Revoke"
                  title="Revoke the grant"
                  action="Revoke"
                  danger
                  run={() => mutate("DELETE", `/api/v1/grants/${encodeURIComponent(grant.id)}`)}
                  onDone={onChange}
                >
                  <p>
                    This takes {money(grant.amountMicros)} out of the {grant.budget} budget at once. If more than the
                    usual limit is already spent, the next request is refused.
                  </p>
                </ActionDialog>
              </TableCell>
            )}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
