"use client";

import Link from "next/link";
import { Fragment } from "react";
import { rowTarget } from "@/components/shortcuts";
import { Empty, PageHeader, Result } from "@/components/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Moment } from "@/components/values";
import { useApi } from "@/lib/api/hooks";
import type { Group, GroupList } from "@/lib/api/types.gen";
import { count } from "@/lib/format";
import { configHref, groupHref, provisioningGuide } from "@/lib/navigation";
import { useNow } from "@/lib/use-now";

export const sourceOf: Record<Group["source"], string> = {
  scim: "Identity provider",
  token: "Sign-in tokens",
};

export function GroupsView() {
  const now = useNow();
  const groups = useApi<GroupList>("/api/v1/groups");
  return (
    <>
      <PageHeader
        title="Groups"
        description="The groups a rule can name. The identity provider sends some, the others are roles in the tokens people sign in with."
      />
      <Result from={groups} rows={8}>
        {({ items }) =>
          items.length ? (
            <>
              <GroupsSentence groups={items} />
              <GroupTable groups={items} now={now} />
            </>
          ) : (
            <Empty title="The gateway knows no group yet">
              A group appears when the identity provider sends it, or when someone signs in with a token that names it
              as a role. <a href={provisioningGuide}>The provisioning guide</a> says how to send groups from Entra.
            </Empty>
          )
        }
      </Result>
    </>
  );
}

/** What the list holds, and how many of its groups no rule names. */
export function GroupsSentence({ groups }: { groups: Group[] }) {
  const sent = groups.filter(({ source }) => source === "scim").length;
  const unused = groups.filter(({ usedBy }) => usedBy.length === 0).length;
  return (
    <p className="max-w-3xl text-lg">
      {groups.length === 1 ? "1 group" : `${count(groups.length)} groups`},{" "}
      {sent === 0
        ? "none from the identity provider"
        : sent === groups.length
          ? "all from the identity provider"
          : `${count(sent)} from the identity provider`}
      .{" "}
      {unused === 0
        ? "A rule names every one of them."
        : unused === 1
          ? "No rule names 1 of them, so being in it changes nothing."
          : `No rule names ${count(unused)} of them, so being in those changes nothing.`}
    </p>
  );
}

function GroupTable({ groups, now }: { groups: Group[]; now: number }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Name</TableHead>
          <TableHead numeric>People</TableHead>
          <TableHead className="max-md:hidden">Comes from</TableHead>
          <TableHead className="max-lg:hidden">Last changed</TableHead>
          <TableHead>Named in</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {groups.map((group) => (
          <TableRow key={group.id}>
            <TableCell>
              <Link href={groupHref(group.id)} {...rowTarget} className="font-bold after:absolute after:inset-0">
                {group.name}
              </Link>
            </TableCell>
            <TableCell numeric>{count(group.members)}</TableCell>
            <TableCell className="max-md:hidden">{sourceOf[group.source]}</TableCell>
            <TableCell className="max-lg:hidden">
              {group.lastSync ? <Moment time={group.lastSync} now={now} /> : null}
            </TableCell>
            <TableCell>
              <UsedBy places={group.usedBy} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

/** A rule of a policy, as the API names it: the kind, then `file:line`. A key of the configuration has no space. */
const isRule = (place: string) => place.includes(" ");

/** The places that name a group. A key of the configuration links to its line, and a rule of a policy is text. */
export function UsedBy({ places }: { places: string[] }) {
  if (places.length === 0) return <span className="text-muted-foreground">No rule</span>;
  return (
    <span className="relative z-10">
      {places.map((place, index) => (
        <Fragment key={place}>
          {index > 0 && ", "}
          {isRule(place) ? (
            <span className="font-mono text-sm break-words">{place}</span>
          ) : (
            <Link href={configHref(place)} className="link font-mono text-sm break-words">
              {place}
            </Link>
          )}
        </Fragment>
      ))}
    </span>
  );
}
