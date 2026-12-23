// The MCP servers of the mock gateway, and what connecting to one does.
import type { ToolConnectionEnd, ToolConnectionStart, ToolServer } from "../src/lib/api/types.gen.ts";

const day = 86_400_000;
const gateway = "https://ai.example.com/mcp/";

/** One server in every state a person can meet. */
export function stageTools(now: number): ToolServer[] {
  const ago = (millis: number) => new Date(now - millis).toISOString();
  return [
    {
      key: "github",
      title: "GitHub",
      description: "Issues, pull requests and code search in the company's organization.",
      url: `${gateway}github`,
      signIn: "personal",
      status: "connected",
      scopes: ["repo", "read:org"],
      connectedAt: ago(12 * day),
      renewedAt: ago(40 * 60_000),
    },
    {
      key: "linear",
      title: "Linear",
      description: "Read and write the issues of your teams.",
      url: `${gateway}linear`,
      signIn: "personal",
      status: "not_connected",
    },
    {
      key: "sentry",
      title: "Sentry",
      description: "Errors of the production services, with their stack traces.",
      url: `${gateway}sentry`,
      signIn: "personal",
      status: "expired",
      connectedAt: ago(95 * day),
    },
    {
      key: "handbook",
      title: "Engineering handbook",
      description: "Search the internal documentation.",
      url: `${gateway}handbook`,
      signIn: "none",
      status: "ready",
    },
    {
      key: "grafana",
      title: "Grafana",
      url: `${gateway}grafana`,
      signIn: "none",
      status: "ready",
    },
  ];
}

/**
 * Starts a sign-in. A real server would show its own page now. The mock skips
 * that page and answers as if the person had said yes, or with the outcome
 * the cookie `mock_consent` names.
 */
export function startConnection(server: ToolServer, consent: string | undefined, now: number): ToolConnectionStart {
  const result = consent ?? "connected";
  if (result === "connected") {
    server.status = "connected";
    server.scopes = server.key === "linear" ? ["read", "write"] : (server.scopes ?? []);
    server.connectedAt = new Date(now).toISOString();
    server.renewedAt = server.connectedAt;
  }
  const answer = new URLSearchParams({ result, server: server.key });
  if (result === "refused") answer.set("detail", "invalid_scope: the scope write is not allowed for this client");
  if (result === "failed") answer.set("detail", "The server's token endpoint answered with status 502.");
  return {
    url: `${process.env.UI_BASE_PATH ?? "/ui"}/tools/connected?${answer}`,
    expiresAt: new Date(now + 10 * 60_000).toISOString(),
  };
}

/** Removes a sign-in. Only Linear has a way to hear of it. */
export function endConnection(server: ToolServer): ToolConnectionEnd {
  const removed = server.status === "connected" || server.status === "expired";
  server.status = "not_connected";
  server.scopes = undefined;
  server.connectedAt = undefined;
  server.renewedAt = undefined;
  return { removed, revoked: removed && server.key !== "sentry" && server.key !== "github" };
}
