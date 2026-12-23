"use client";

import { More } from "@/components/more";
import { Empty, PageHeader, Result } from "@/components/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Moment, ShortId, UserName } from "@/components/values";
import { usePages } from "@/lib/api/hooks";
import type { AuditList } from "@/lib/api/types.gen";
import { moment, money } from "@/lib/format";
import { useNow } from "@/lib/use-now";

/** The actions the gateway records, in words. An unknown one is shown as it is. */
const actions: Record<string, string> = {
  "user.block": "Blocked a person",
  "user.unblock": "Unblocked a person",
  "grant.create": "Gave a grant",
  "grant.delete": "Took back a grant",
  "shadow.start": "Started a shadow run",
  "shadow.stop": "Stopped a shadow run",
  "content.read": "Read what a request carried",
  "mcp.connect": "Signed in at an MCP server",
  "mcp.disconnect": "Removed their sign-in at an MCP server",
  "mcp.tools.approve": "Approved tools of an MCP server",
  "mcp.tools.revoke": "Revoked a tool of an MCP server",
  "mcp.off": "Switched MCP off for everyone",
  "mcp.on": "Switched MCP on again",
  "mcp.server.disable": "Switched an MCP server off",
  "mcp.server.enable": "Switched an MCP server on again",
  "mcp.session.end": "Ended an MCP session",
  "mcp.client.allow": "Allowed a program to use an MCP server",
  "mcp.client.revoke": "Took a program's access to an MCP server away",
  "mcp.user.disconnect": "Disconnected a person from MCP servers",
};

/** How a sign-in at an MCP server ended, in words. */
const results: Record<string, string> = {
  connected: "connected",
  canceled: "the person said no",
  refused: "the server refused",
  "other-user": "the link was made for somebody else",
  failed: "the gateway could not finish it",
};

interface Detail {
  name: string;
  value: string;
  /** An ID is shown short, with the whole of it on hover. */
  id?: boolean;
}

/** The details the gateway writes down, in words. An unknown one is shown as it is. */
const details: Record<string, (value: string, now: number) => Detail> = {
  reason: (value) => ({ name: "because", value: `“${value}”` }),
  amountMicros: (value) => ({ name: "amount", value: money(Number(value)) }),
  budget: (value) => ({ name: "budget", value }),
  samplePercent: (value) => ({ name: "share of requests", value: `${value}%` }),
  mode: (value) => ({ name: "mode", value }),
  endsAt: (value, now) => ({ name: "until", value: moment(value, now) }),
  grant: (value) => ({ name: "grant", value, id: true }),
  run: (value) => ({ name: "run", value, id: true }),
  result: (value) => ({ name: "result", value: results[value] ?? value }),
  tools: (value) => ({ name: "tools", value }),
  revoked: (value) => ({ name: "server told", value: value === "true" ? "yes" : "no" }),
  server: (value) => ({ name: "server", value: value || "all of them" }),
  removed: (value) => ({ name: "sign-ins removed at", value: value || "none" }),
  disconnect: (value) => ({ name: "sign-ins removed", value }),
  session: (value) => ({ name: "session", value, id: true }),
  program: (value) => ({ name: "program", value }),
  client: (value) => ({ name: "calls itself", value }),
  redirect: (value) => ({ name: "answered at", value }),
};

/** What an entry says beyond who did what to whom: the reason first, IDs last. */
export function detailsOf(entry: Record<string, string>, now: number): Detail[] {
  const order = Object.keys(details);
  const place = (name: string) => (order.includes(name) ? order.indexOf(name) : order.length - 2.5);
  return Object.entries(entry)
    .sort(([left], [right]) => place(left) - place(right) || left.localeCompare(right))
    .map(([name, value]) => details[name]?.(String(value), now) ?? { name, value: String(value) });
}

function Details({ entry, now }: { entry?: Record<string, string>; now: number }) {
  const list = detailsOf(entry ?? {}, now);
  if (list.length === 0) return null;
  return (
    <p>
      {list.map(({ name, value, id }) => (
        <span key={name} className="mr-4 inline-block">
          <span className="text-muted-foreground">{name}</span> {id ? <ShortId id={value} /> : value}
        </span>
      ))}
    </p>
  );
}

export function AuditView() {
  const now = useNow();
  const pages = usePages<AuditList>("/api/v1/audit", ({ nextPage }) => (nextPage ? { page: nextPage } : undefined));
  return (
    <>
      <PageHeader title="Audit log" description="Every change an admin made, and every sign-in at an MCP server." />
      <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={12}>
        {(entries) =>
          entries.length ? (
            <div>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>When</TableHead>
                    <TableHead className="max-md:hidden">Who</TableHead>
                    <TableHead>Did what</TableHead>
                    <TableHead className="max-md:hidden">To</TableHead>
                    <TableHead className="max-md:hidden">Details</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {entries.map((entry) => (
                    <TableRow key={`${entry.at} ${entry.action} ${entry.target}`}>
                      <TableCell>
                        <Moment time={entry.at} now={now} />
                      </TableCell>
                      <TableCell className="max-md:hidden">
                        <UserName id={entry.actor} name={entry.actorName} />
                      </TableCell>
                      <TableCell className="md:whitespace-nowrap">
                        <span className="font-semibold" title={entry.action}>
                          {actions[entry.action] ?? entry.action}
                        </span>
                        {/* A phone has no room for five columns, so the rest of the row stands below. */}
                        <div className="mt-1 space-y-1 md:hidden">
                          <p>
                            <span className="text-muted-foreground">to</span>{" "}
                            <UserName id={entry.target} name={entry.targetName} />{" "}
                            <span className="text-muted-foreground">by</span>{" "}
                            <UserName id={entry.actor} name={entry.actorName} />
                          </p>
                          <Details entry={entry.details} now={now} />
                        </div>
                      </TableCell>
                      <TableCell className="max-md:hidden">
                        <UserName id={entry.target} name={entry.targetName} />
                      </TableCell>
                      <TableCell className="min-w-64 max-md:hidden">
                        <Details entry={entry.details} now={now} />
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <More pages={pages} />
            </div>
          ) : (
            <Empty title="Nothing has been written down yet">
              Blocks, grants, shadow runs and sign-ins at MCP servers are written down here as they happen.
            </Empty>
          )
        }
      </Result>
    </>
  );
}
