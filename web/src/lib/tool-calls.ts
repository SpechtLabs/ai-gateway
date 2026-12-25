import { withParams } from "@/lib/api/client";
import type { ToolCall } from "@/lib/api/types.gen";
import { count } from "@/lib/format";
import type { Range } from "@/lib/url-state";

/** What the gateway decided about a call. One it doesn't know went through, as far as the page can tell. */
export type Decision = "allowed" | "flagged" | "redacted" | "denied";

export function decisionOf(call: Pick<ToolCall, "decision">): Decision {
  return (["flagged", "redacted", "denied"] as const).find((known) => known === call.decision) ?? "allowed";
}

/** The choices of the list. "all" asks for no decision. */
export const decisionChoices = [
  { value: "all", label: "All" },
  { value: "denied", label: "Refused" },
  { value: "redacted", label: "Secret taken out" },
  { value: "flagged", label: "Noted" },
] as const;

export interface CallQuery {
  range: Range;
  /** The person, or nothing for everybody. */
  user?: string;
  server?: string;
  tool?: string;
  /** A value of decisionChoices. */
  decision?: string;
  /** The ID of one session of a client. */
  session?: string;
}

export function callsPath({ range, user, server, tool, decision, session }: CallQuery): string {
  return withParams("/api/v1/mcp/calls", {
    from: range.from,
    to: range.to,
    user,
    server: server || undefined,
    tool: tool || undefined,
    session: session || undefined,
    decision: decisionChoices.some(({ value }) => value === decision && value !== "all") ? decision : undefined,
  });
}

export interface Tally {
  calls: number;
  denied: number;
  redacted: number;
  flagged: number;
}

export function tally(calls: readonly Pick<ToolCall, "decision">[]): Tally {
  const counted = { calls: calls.length, denied: 0, redacted: 0, flagged: 0 };
  for (const call of calls) {
    const decision = decisionOf(call);
    if (decision !== "allowed") counted[decision] += 1;
  }
  return counted;
}

function times(value: number, one: string, many: string): string {
  return value === 1 ? `1 ${one}` : `${count(value)} ${many}`;
}

/**
 * The sentence above the list. It counts what is loaded: with more pages to
 * come it says so, instead of a total nobody has.
 */
export function callsLead(
  items: readonly Pick<ToolCall, "decision">[],
  { more, everyone, days, filtered }: { more: boolean; everyone: boolean; days: number; filtered: boolean },
): string {
  const { calls, denied, redacted, flagged } = tally(items);
  const when = days === 1 ? "Today" : `In the last ${days} days`;
  const who = everyone ? "people's agents" : "your agent";
  const start = `${when} ${who} made ${more ? "more than " : ""}${times(calls, "tool call", "tool calls")}${filtered ? " like this" : ""}.`;
  if (filtered) return start;

  const parts = [
    denied ? `refused ${denied === calls ? (calls === 1 ? "it" : "all of them") : count(denied)}` : "",
    redacted ? `took a secret out of ${count(redacted)}` : "",
    flagged ? `noted ${count(flagged)} for a rule` : "",
  ].filter(Boolean);
  if (!parts.length) return `${start} The gateway let ${more ? "these" : calls === 1 ? "it" : "all of them"} through.`;

  const list = parts.length > 1 ? `${parts.slice(0, -1).join(", ")} and ${parts.at(-1)}` : parts[0];
  return `${start} ${more ? "Of the ones below, the" : "The"} gateway ${list}.`;
}

const clients: Record<string, string> = {
  "claude-code": "Claude Code",
  codex: "Codex",
  opencode: "OpenCode",
  cursor: "Cursor",
};

/** The program that called, as its makers write it. */
export function clientName(call: Pick<ToolCall, "client" | "clientVersion">): string {
  if (!call.client) return "";
  const name = clients[call.client] ?? call.client;
  return call.clientVersion ? `${name} ${call.clientVersion}` : name;
}

/** 0 B, 512 B, 1.4 kB, 2.0 MB. */
export function bytes(size: number): string {
  if (size < 1_000) return `${size} B`;
  if (size < 1_000_000) return `${(size / 1_000).toFixed(1)} kB`;
  return `${(size / 1_000_000).toFixed(1)} MB`;
}

/** The address of the list with what one session called, by whoever it was. */
export function sessionCallsHref(session: string): string {
  return `/tools?show=calls&scope=all&session=${encodeURIComponent(session)}`;
}

/** The address of the list with one server chosen. */
export function callsHref(server?: string): string {
  return server ? `/tools?show=calls&server=${encodeURIComponent(server)}` : "/tools?show=calls";
}
