"use client";

import { Ban, Search, Users } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { More } from "@/components/more";
import { rowTarget } from "@/components/shortcuts";
import { Empty, PageHeader, Panel, Result } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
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
      <PageHeader title="Users" description="Everyone who signed in or sent a request." />
      <form
        className="flex gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          setQuery(text.trim());
        }}
      >
        <div className="relative w-full max-w-80">
          <Search aria-hidden className="absolute top-2 left-2.5 size-4 text-muted-foreground" />
          <Input
            type="search"
            data-filter-input=""
            aria-label="Name or ID"
            placeholder="Name or ID"
            className="pl-8"
            value={text}
            onChange={(event) => setText(event.target.value)}
          />
        </div>
        <Button type="submit" variant="outline">
          Search
        </Button>
      </form>
      <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={10}>
        {(users) =>
          users.length ? (
            <Panel>
              <UserTable users={users} now={now} />
              <More pages={pages} />
            </Panel>
          ) : (
            <Empty icon={Users} title={query ? "No user matches" : "Nobody has signed in yet"}>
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
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead>Name</TableHead>
          <TableHead className="max-md:hidden">ID</TableHead>
          <TableHead>Groups</TableHead>
          <TableHead className="max-lg:hidden">First seen</TableHead>
          <TableHead className="max-sm:hidden">Last seen</TableHead>
          <TableHead numeric className="max-md:hidden" title="Requests of the last 7 days whose cost is an estimate">
            Estimated
          </TableHead>
          <TableHead>State</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {users.map((user) => (
          <TableRow key={user.id}>
            <TableCell>
              <Link href={userHref(user.id)} {...rowTarget} className="font-medium after:absolute after:inset-0">
                {user.name || "No name"}
              </Link>
            </TableCell>
            <TableCell className="max-md:hidden">
              <ShortId id={user.id} className="text-muted-foreground" />
            </TableCell>
            <TableCell>
              <span className="flex flex-wrap gap-1">
                {user.groups.map((group) => (
                  <Badge key={group} variant="outline">
                    {group}
                  </Badge>
                ))}
              </span>
            </TableCell>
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
                <span className="text-muted-foreground">{count(user.estimatedRequests)}</span>
              )}
            </TableCell>
            <TableCell>
              {user.blocked ? (
                <Badge variant="critical" title={user.blockReason}>
                  <Ban aria-hidden />
                  Blocked
                </Badge>
              ) : (
                <Badge variant="good">Active</Badge>
              )}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
