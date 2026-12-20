"use client";

import { Ban, Search } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { More } from "@/components/more";
import { rowTarget } from "@/components/shortcuts";
import { Empty, PageHeader, Result } from "@/components/states";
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
      <PageHeader
        title="People"
        description="Everyone who signed in or sent a request, and everyone the identity provider sent. Open someone to see their budgets, give a grant or block them."
      />
      <form
        className="flex gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          setQuery(text.trim());
        }}
      >
        <div className="relative w-full max-w-80">
          <Search aria-hidden className="absolute top-2.5 left-3 size-4" />
          <Input
            type="search"
            data-filter-input=""
            aria-label="Name, user name or ID"
            placeholder="Name, user name or ID"
            className="pl-9"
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
            <div>
              <UserTable users={users} now={now} />
              <More pages={pages} />
            </div>
          ) : (
            <Empty title={query ? `Nobody matches "${query}"` : "Nobody is here yet"}>
              The gateway knows people once they send a request or sign in here, and once the identity provider sends
              them.
            </Empty>
          )
        }
      </Result>
    </>
  );
}

const never = <span className="text-muted-foreground">No request yet</span>;

/** The groups the identity provider put someone in, and the ones only their token names. */
export function groupsOf(user: User): string[] {
  const provisioned = user.provisionedGroups.map(({ name }) => name);
  return [...provisioned, ...user.groups.filter((group) => !provisioned.includes(group))];
}

function UserTable({ users, now }: { users: User[]; now: number }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Name</TableHead>
          <TableHead className="max-md:hidden">ID</TableHead>
          <TableHead>Groups</TableHead>
          <TableHead className="max-lg:hidden">First seen</TableHead>
          <TableHead className="max-sm:hidden">Last seen</TableHead>
          <TableHead
            numeric
            className="max-md:hidden"
            title="Requests of the last 7 days that were cut off before the provider counted them, so their cost is an estimate"
          >
            Cut off early
          </TableHead>
          <TableHead>Access</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {users.map((user) => (
          <TableRow key={user.id}>
            <TableCell>
              <Link href={userHref(user.id)} {...rowTarget} className="font-bold after:absolute after:inset-0">
                {user.name || "No name"}
              </Link>
            </TableCell>
            <TableCell className="max-md:hidden">
              <ShortId id={user.id} className="text-muted-foreground" />
            </TableCell>
            <TableCell>{groupsOf(user).join(", ")}</TableCell>
            <TableCell className="max-lg:hidden">
              {user.firstSeen ? <Moment time={user.firstSeen} now={now} /> : never}
            </TableCell>
            <TableCell className="max-sm:hidden">
              {user.lastSeen ? <Moment time={user.lastSeen} now={now} /> : never}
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
              ) : user.active ? (
                <span className="text-muted-foreground">Allowed</span>
              ) : (
                <Badge variant="critical" title="The identity provider disabled or deleted the account">
                  <Ban aria-hidden />
                  Deactivated
                </Badge>
              )}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
