// Programs that sign in to the mock gateway with OAuth: what they ask a
// person to allow, and what people allowed.
import type { ClientAuthorization, ClientGrant, ToolServer, User } from "../src/lib/api/types.gen.ts";

const hour = 3_600_000;
const day = 24 * hour;

/**
 * The requests the mock knows, by ID, one for every state of the consent
 * page. Any other ID has run out.
 */
const requests: Record<string, Omit<ClientAuthorization, "id" | "serverTitle">> = {
  editor: {
    client: "Cursor",
    clientId: "cursor",
    known: "entered",
    redirectTo: "this computer",
    server: "github",
    allowed: true,
    days: 30,
  },
  document: {
    client: "Zed",
    clientId: "https://zed.dev/oauth/client.json",
    known: "document",
    redirectTo: "zed.dev",
    server: "linear",
    allowed: true,
    days: 30,
  },
  registered: {
    client: "GitHub Official Sign-in Helper",
    clientId: "dyn_9f2c41d07b3e",
    known: "registered",
    redirectTo: "this computer",
    server: "github",
    allowed: true,
    hours: 12,
  },
  app: {
    client: "Notes for Mac",
    clientId: "notes-mac",
    known: "entered",
    redirectTo: "the app that opens notes://",
    server: "handbook",
    allowed: true,
    days: 30,
  },
  denied: {
    client: "Cursor",
    clientId: "cursor",
    known: "entered",
    redirectTo: "this computer",
    server: "sentry",
    allowed: false,
    days: 30,
  },
  unknown: {
    problem: 'The gateway doesn\'t know the program that sent you here. It called itself "totally-legit".',
    allowed: false,
  },
  redirect: {
    problem:
      'The program "Cursor" asked to be answered at an address it never registered. Somebody may be posing as it.',
    allowed: false,
  },
};

/** What a program asks for, or nothing for a request that ran out or was answered. */
export function authorizationOf(
  id: string,
  servers: readonly ToolServer[],
  answered: ReadonlySet<string>,
): ClientAuthorization | undefined {
  const request = requests[id];
  if (!request || answered.has(id)) return undefined;
  return { id, ...request, serverTitle: servers.find((server) => server.key === request.server)?.title };
}

/** Programs people allowed: three of the signed-in person, and some of others. */
export function stageClientGrants(
  now: number,
  me: string,
  users: readonly User[],
  servers: readonly ToolServer[],
): ClientGrant[] {
  const at = (millis: number) => new Date(now + millis).toISOString();
  const title = (key: string) => servers.find((server) => server.key === key)?.title;
  const rows = [
    { user: me, client: "Cursor", clientId: "cursor", server: "github", created: -9 * day, used: -22 * 60_000 },
    {
      user: me,
      client: "Zed",
      clientId: "https://zed.dev/oauth/client.json",
      server: "linear",
      created: -2 * day,
      used: -5 * hour,
    },
    {
      user: me,
      client: "Gemini CLI",
      clientId: "dyn_41c07be2a9d3",
      server: "handbook",
      created: -29 * day,
      used: -11 * day,
    },
    {
      user: users[2 % users.length].id,
      client: "Cursor",
      clientId: "cursor",
      server: "github",
      created: -3 * day,
      used: -hour,
    },
    {
      user: users[5 % users.length].id,
      client: "VS Code",
      clientId: "https://vscode.dev/oauth/client.json",
      server: "sentry",
      created: -day,
      used: -40 * 60_000,
    },
  ];
  return rows.map((row, index) => ({
    id: `0196f3a2-7c1${index}-7d4e-9b3a-5e6f7a8b9c0${index}`,
    user: row.user,
    userName: users.find((user) => user.id === row.user)?.name,
    client: row.client,
    clientId: row.clientId,
    server: row.server,
    serverTitle: title(row.server),
    createdAt: at(row.created),
    usedAt: at(row.used),
    expiresAt: at(row.created + 30 * day),
  }));
}
