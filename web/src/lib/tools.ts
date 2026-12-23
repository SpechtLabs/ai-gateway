import type { ToolServer } from "@/lib/api/types.gen";

/** Where a person stands with an MCP server. */
export type ToolStatus = "expired" | "not_connected" | "connected" | "ready";

// What needs the person comes first.
const order: readonly ToolStatus[] = ["expired", "not_connected", "connected", "ready"];

/** A status this UI doesn't know yet is one that needs nothing. */
export function statusOf(server: ToolServer): ToolStatus {
  return order.find((status) => status === server.status) ?? "ready";
}

export function needsSignIn(server: ToolServer): boolean {
  const status = statusOf(server);
  return status === "expired" || status === "not_connected";
}

/** The servers that wait for the person first, then by name. */
export function sorted(servers: readonly ToolServer[]): ToolServer[] {
  return [...servers].sort(
    (left, right) =>
      order.indexOf(statusOf(left)) - order.indexOf(statusOf(right)) || left.title.localeCompare(right.title),
  );
}

/** The sentence that answers the page: is there something to do? */
export function lead(servers: readonly ToolServer[]): string {
  // What is switched off is the news: no sign-in helps while it lasts.
  const off = servers.filter((server) => server.off);
  if (off.length > 0 && off.length === servers.length) {
    return servers.length === 1 ? `${servers[0].title} is switched off.` : "Every server is switched off.";
  }
  if (off.length === 1) return `${off[0].title} is switched off. ${rest(servers.filter((server) => !server.off))}`;
  if (off.length > 1) return `${off.length} servers are switched off. ${rest(servers.filter((server) => !server.off))}`;
  return rest(servers);
}

/** The sentence about the servers that are on. */
function rest(servers: readonly ToolServer[]): string {
  const waiting = servers.filter(needsSignIn);
  if (waiting.length === 0) {
    return servers.length === 1
      ? `${servers[0].title} is ready to use.`
      : `All ${servers.length} servers are ready to use.`;
  }
  if (waiting.length === 1) {
    const [server] = waiting;
    return statusOf(server) === "expired"
      ? `Your sign-in at ${server.title} has ended.`
      : `${server.title} waits for your sign-in.`;
  }
  return `${waiting.length} of ${servers.length} servers wait for your sign-in.`;
}

/** The gateway's own page that asks before it sends the person to a server. */
export function connectHref(key: string): string {
  return `/tools/connect?server=${encodeURIComponent(key)}`;
}

export function connectionPath(key: string): string {
  return `/api/v1/mcp/servers/${encodeURIComponent(key)}/connection`;
}

/** How a sign-in ended, as the gateway names it in the address of the result page. */
export type Outcome = "connected" | "canceled" | "expired" | "other-user" | "refused" | "failed";

const outcomes: readonly Outcome[] = ["connected", "canceled", "expired", "other-user", "refused", "failed"];

export interface Ending {
  outcome: Outcome;
  title: string;
  /** What happened, and what it means for the person. */
  body: string;
  /** Whether starting again can help. */
  again: boolean;
}

/** What the result page says. `name` is the server's title, if the gateway said which server it was. */
export function ending(result: string | null, name?: string): Ending {
  const outcome = outcomes.find((known) => known === result) ?? "failed";
  const server = name ?? "the server";
  switch (outcome) {
    case "connected":
      return {
        outcome,
        title: `${name ?? "The server"} is connected`,
        body: "Go back to your coding agent and ask again. You can close this tab.",
        again: false,
      };
    case "canceled":
      return {
        outcome,
        title: "Nothing was connected",
        body: `You said no at ${server}, so the gateway got no access. Nothing changed.`,
        again: true,
      };
    case "expired":
      return {
        outcome,
        title: "This sign-in link no longer works",
        body: "A link works once and for ten minutes. Nothing was connected.",
        again: true,
      };
    case "other-user":
      return {
        outcome,
        title: "This link was made for someone else",
        body: "A sign-in only counts in the browser of the person who started it, so nothing was connected. If somebody sent you this link, don't use it: start your own.",
        again: true,
      };
    case "refused":
      return {
        outcome,
        title: `${name ?? "The server"} refused the sign-in`,
        body: "Nothing was connected. If it happens again, send the line below to the people who run the gateway.",
        again: true,
      };
    default:
      return {
        outcome,
        title: "The sign-in could not be finished",
        body: "Nothing was connected. If it happens again, send the line below to the people who run the gateway.",
        again: true,
      };
  }
}
