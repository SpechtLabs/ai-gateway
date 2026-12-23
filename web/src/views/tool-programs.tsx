"use client";

import { useState } from "react";
import { ActionDialog } from "@/components/action-dialog";
import { Empty, Result } from "@/components/states";
import { Id, Moment } from "@/components/values";
import { mutate, withParams } from "@/lib/api/client";
import { type Loaded, useApi } from "@/lib/api/hooks";
import type { ClientGrant, ClientGrantList } from "@/lib/api/types.gen";
import { grantPath, sortedGrants } from "@/lib/tool-clients";

/** The programs of the signed-in person, or of somebody else for viewers and admins. */
export function usePrograms(user?: string): Loaded<ClientGrantList> {
  return useApi<ClientGrantList>(withParams("/api/v1/mcp/clients", { user }));
}

/**
 * Programs that signed in with OAuth and may use a server in a person's
 * name, each with a way to take that back.
 */
export function Programs({
  programs,
  now,
  whose,
  canRemove = true,
}: {
  programs: Loaded<ClientGrantList>;
  now: number;
  /** The person's name on somebody else's page. Without it the list is the reader's own. */
  whose?: string;
  canRemove?: boolean;
}) {
  const [removed, setRemoved] = useState<ClientGrant>();
  return (
    <>
      {removed && (
        <p role="status" className="max-w-3xl rounded-sm bg-good-wash p-4">
          <span className="font-bold">
            {removed.client} can't use {removed.serverTitle || removed.server} {whose ? `as ${whose}` : "as you"} any
            more.
          </span>{" "}
          What it holds stops working within seconds. It has to ask again.
        </p>
      )}
      <Result from={programs} rows={3}>
        {({ items }) =>
          items.length ? (
            <ul className="border-t-2 border-foreground">
              {sortedGrants(items).map((grant) => (
                <ProgramRow
                  key={grant.id}
                  grant={grant}
                  now={now}
                  whose={whose}
                  canRemove={canRemove}
                  onRemoved={(gone) => {
                    setRemoved(gone);
                    programs.reload();
                  }}
                />
              ))}
            </ul>
          ) : (
            <Empty title={whose ? `${whose} allowed no program` : "You allowed no program yet"}>
              A coding agent or an editor that signs in to an MCP server by itself opens a page of the gateway that asks
              you first. What you allow there is listed here.
            </Empty>
          )
        }
      </Result>
    </>
  );
}

function ProgramRow({
  grant,
  now,
  whose,
  canRemove,
  onRemoved,
}: {
  grant: ClientGrant;
  now: number;
  whose?: string;
  canRemove: boolean;
  onRemoved: (grant: ClientGrant) => void;
}) {
  const server = grant.serverTitle || grant.server;
  // On a person's page the list sits below a heading of its own.
  const Heading = whose ? "h3" : "h2";
  return (
    <li className="grid gap-x-8 gap-y-3 border-b py-5 md:grid-cols-[minmax(0,1fr)_auto] md:items-start">
      <div className="min-w-0">
        <Heading className="text-xl leading-tight font-bold">
          {grant.client} <span className="font-normal text-muted-foreground">uses</span> {server}
        </Heading>
        <p className="mt-1 max-w-prose text-pretty text-muted-foreground">
          Allowed <Moment time={grant.createdAt} now={now} />, last renewed <Moment time={grant.usedAt} now={now} />.
          Asks again <Moment time={grant.expiresAt} now={now} />.
        </p>
        <p className="mt-1 flex min-w-0 flex-wrap items-center gap-x-1 text-muted-foreground">
          It calls itself <Id value={grant.clientId} what="the program's ID" />
        </p>
      </div>
      {canRemove && (
        <div className="flex md:justify-end">
          <ActionDialog
            trigger="Remove"
            title={`Remove ${grant.client} from ${server}`}
            action={`Remove ${grant.client}`}
            danger
            run={async () => onRemoved(await mutate<ClientGrant>("DELETE", grantPath(grant.id)))}
            onDone={() => {}}
          >
            <p>
              {grant.client} can't use {server} {whose ? `as ${whose}` : "as you"} from then on. What it holds stops
              working within seconds, on every copy of it that signed in with this answer.
            </p>
            <p>
              {whose
                ? `${whose} can allow it again when it asks.`
                : `Your own sign-in at ${server} stays. You can allow ${grant.client} again when it asks.`}
            </p>
          </ActionDialog>
        </div>
      )}
    </li>
  );
}
