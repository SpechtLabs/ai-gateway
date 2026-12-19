"use client";

import { Ban } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { More } from "@/components/more";
import { rowTarget } from "@/components/shortcuts";
import { Empty, PageHeader, Result } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Table, TableCell, TableHead, TableRow } from "@/components/ui/table";
import { Moment, ShortId } from "@/components/values";
import { withParams } from "@/lib/api/client";
import { usePages } from "@/lib/api/hooks";
import type { User, UserList } from "@/lib/api/types.gen";
import { count } from "@/lib/format";
import { userHref } from "@/lib/navigation";
import { useUrlState } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";

/** From here on, estimated costs are worth a look: someone may hang up early on purpose. */
export const manyEstimates = 50;

export function UsersView() {
  const now = useNow();
  const [query, setQuery] = useUrlState("q");
  const [text, setText] = useState(query);
  const pages = usePages<UserList>(withParams("/api/v1/users", { q: query }), ({ nextPage }) =>
    nextPage ? { page: nextPage } : undefined,
  );

  return (
    <>
      <PageHeader title="Users" />
      <form
        className="mb-3 flex gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          setQuery(text.trim());
        }}
      >
        <Input
          type="search"
          data-filter-input=""
          aria-label="Name or ID"
          placeholder="Name or ID"
          className="max-w-80"
          value={text}
          onChange={(event) => setText(event.target.value)}
        />
        <Button type="submit">Search</Button>
      </form>
      <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={10}>
        {(users) =>
          users.length ? (
            <>
              <UserTable users={users} now={now} />
              <More pages={pages} />
            </>
          ) : (
            <Empty title={query ? "No user matches" : "Nobody has signed in yet"}>
              The gateway only knows people who sent a request or signed in here at least once.
            </Empty>
          )
        }
      </Result>
    </>
  );
}

function UserTable({ users, now }: { users: User[]; now: number }) {
  return (
    <Table>
      <thead>
        <tr>
          <TableHead>Name</TableHead>
          <TableHead className="max-md:hidden">ID</TableHead>
          <TableHead>Groups</TableHead>
          <TableHead className="max-lg:hidden">First seen</TableHead>
          <TableHead className="max-sm:hidden">Last seen</TableHead>
          <TableHead numeric className="max-md:hidden" title="Requests of the last 7 days whose cost is an estimate">
            Estimated
          </TableHead>
          <TableHead>State</TableHead>
        </tr>
      </thead>
      <tbody>
        {users.map((user) => (
          <TableRow key={user.id}>
            <TableCell>
              <Link href={userHref(user.id)} {...rowTarget} className="after:absolute after:inset-0">
                {user.name || "No name"}
              </Link>
            </TableCell>
            <TableCell className="max-md:hidden">
              <ShortId id={user.id} className="text-ink-soft" />
            </TableCell>
            <TableCell>{user.groups.join(", ")}</TableCell>
            <TableCell className="max-lg:hidden">
              <Moment time={user.firstSeen} now={now} />
            </TableCell>
            <TableCell className="max-sm:hidden">
              <Moment time={user.lastSeen} now={now} />
            </TableCell>
            <TableCell numeric className="max-md:hidden">
              {user.estimatedRequests >= manyEstimates ? (
                <Badge variant="warning">{count(user.estimatedRequests)}</Badge>
              ) : (
                <span className="text-ink-soft">{count(user.estimatedRequests)}</span>
              )}
            </TableCell>
            <TableCell>
              {user.blocked ? (
                <Badge variant="critical" title={user.blockReason}>
                  <Ban aria-hidden />
                  Blocked
                </Badge>
              ) : (
                <span className="text-ink-soft">Active</span>
              )}
            </TableCell>
          </TableRow>
        ))}
      </tbody>
    </Table>
  );
}
