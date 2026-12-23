// The calls of MCP tools of the mock gateway: most went through, and one of
// each kind the gateway did something about.
import type { ToolCall, User } from "../src/lib/api/types.gen.ts";

const minute = 60_000;

interface Staged {
  ago: number;
  who: number;
  server: string;
  tool: string;
  client: string;
  took: number;
  size: number;
  decision?: string;
  reason?: string;
  rule?: string;
  why?: string;
  secrets?: string[];
  session?: string;
}

const staged: Staged[] = [
  {
    ago: 4,
    who: 0,
    server: "github",
    tool: "delete_repository",
    client: "claude-code",
    took: 0,
    size: 31,
    decision: "denied",
    reason: "not_approved",
    why: "No administrator approved this tool.",
  },
  { ago: 6, who: 0, server: "github", tool: "search_code", client: "claude-code", took: 412, size: 58 },
  {
    ago: 9,
    who: 3,
    server: "github",
    tool: "create_issue",
    client: "codex",
    took: 655,
    size: 1_840,
    decision: "redacted",
    reason: "secret_found",
    secrets: ["github-token"],
    why: "The arguments held something that looks like a secret (github-token). The gateway took it out, and the call went on without it.",
  },
  { ago: 14, who: 0, server: "handbook", tool: "search", client: "claude-code", took: 87, size: 24 },
  { ago: 15, who: 0, server: "handbook", tool: "read_page", client: "claude-code", took: 140, size: 40 },
  {
    ago: 38,
    who: 0,
    server: "github",
    tool: "merge_pull_request",
    client: "claude-code",
    took: 1_840,
    size: 96,
    decision: "flagged",
    reason: "write_access",
    rule: "tool/main.sigil:6",
    why: 'The rule at tool/main.sigil:6 noted it, with the reason "write_access".',
  },
  {
    ago: 61,
    who: 5,
    server: "sentry",
    tool: "resolve_issue",
    client: "cursor",
    took: 0,
    size: 44,
    decision: "denied",
    reason: "contractors_read_only",
    rule: "tool/main.sigil:9",
    why: 'The rule at tool/main.sigil:9 denied it, with the reason "contractors_read_only".',
    session: "0b6f6c1e-9d0a-4f8e-b1a2-5c4d3e2f1a0b",
  },
  { ago: 95, who: 2, server: "github", tool: "list_issues", client: "opencode", took: 230, size: 18 },
  { ago: 26 * 60, who: 0, server: "github", tool: "list_issues", client: "claude-code", took: 198, size: 18 },
  { ago: 3 * 24 * 60, who: 4, server: "handbook", tool: "search", client: "codex", took: 64, size: 30 },
];

/** The newest first, as the gateway lists them. */
export function stageCalls(now: number, users: readonly User[]): ToolCall[] {
  return staged.map((call, index) => {
    const user = users[call.who % users.length];
    return {
      id: `019b76da-a800-7a1a-8000-${String(staged.length - index).padStart(12, "0")}`,
      at: new Date(now - call.ago * minute).toISOString(),
      user: user.id,
      userName: user.name,
      client: call.client,
      clientVersion: call.client === "claude-code" ? "2.1.0" : undefined,
      session: call.session,
      revision: call.session ? "2025-11-25" : "2026-07-28",
      server: call.server,
      tool: call.tool,
      decision: call.decision ?? "allowed",
      reason: call.reason,
      rule: call.rule,
      why: call.why,
      secrets: call.secrets,
      status: 200,
      durationMillis: call.took,
      argumentBytes: call.size,
    };
  });
}
