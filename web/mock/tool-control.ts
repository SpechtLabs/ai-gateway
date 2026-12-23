// What administrators switch off about MCP in the mock gateway, the
// sessions of its clients, and who is signed in where.
import type {
  ControlledServer,
  PersonConnection,
  ToolControl,
  ToolDisconnection,
  ToolServer,
  ToolSession,
  ToolStop,
  User,
} from "../src/lib/api/types.gen.ts";

const minute = 60_000;
const day = 1440 * minute;

export interface MockControl {
  off?: ToolStop;
  disabled: Record<string, ToolStop>;
  connections: PersonConnection[];
  sessions: ToolSession[];
}

/** Sessions of clients of an older revision: one that runs away, one that is quiet, one that was ended. */
const sessions = [
  {
    id: "0b6f6c1e-9d0a-4f8e-b1a2-5c4d3e2f1a0b",
    who: 5,
    server: "sentry",
    client: "cursor",
    first: 190,
    last: 1,
    calls: 1284,
    denied: 311,
  },
  {
    id: "5e2a91c7-3b44-4d0e-8f19-a7c2d6e0b3f8",
    who: 2,
    server: "github",
    client: "opencode",
    first: 95,
    last: 12,
    calls: 41,
    denied: 0,
  },
  {
    id: "c84d1f02-6a7b-4e53-9c1d-2f0e8b7a6d45",
    who: 0,
    server: "github",
    client: "vscode",
    first: 600,
    last: 340,
    calls: 9,
    denied: 2,
  },
  {
    id: "91f3b8d4-0c2e-4a6f-b7d1-3e5a9c8f2b60",
    who: 3,
    server: "linear",
    client: "",
    first: 22 * 60,
    last: 21 * 60,
    calls: 3,
    denied: 0,
    ended: 20 * 60,
  },
] as const;

export function stageControl(now: number, users: readonly User[], servers: readonly ToolServer[]): MockControl {
  const ago = (millis: number) => new Date(now - millis).toISOString();
  const connections: PersonConnection[] = [];
  servers
    .filter(({ signIn }) => signIn === "personal")
    .forEach((server, at) => {
      users.slice(0, Math.max(1, users.length - 2 * at)).forEach((user, index) => {
        connections.push({
          user: user.id,
          userName: user.name,
          server: server.key,
          lost: (index + at) % 5 === 4,
          connectedAt: ago((index * 9 + at * 4 + 1) * day),
          renewedAt: ago((index * 7 + 3) * minute),
        });
      });
    });
  return {
    disabled: {
      linear: {
        at: ago(26 * 60 * minute),
        by: users[1 % users.length].id,
        byName: users[1 % users.length].name,
        reason: "Linear reported a breach. Back once they confirm it is closed.",
      },
    },
    connections,
    sessions: sessions.map((session) => {
      const user = users[session.who % users.length];
      return {
        session: session.id,
        user: user.id,
        userName: user.name,
        server: session.server,
        client: session.client || undefined,
        first: ago(session.first * minute),
        last: ago(session.last * minute),
        calls: session.calls,
        denied: session.denied,
        ended:
          "ended" in session
            ? {
                at: ago(session.ended * minute),
                by: users[1 % users.length].id,
                byName: users[1 % users.length].name,
                reason: "Stuck in a loop",
              }
            : undefined,
      };
    }),
  };
}

export function controlState(control: MockControl, servers: readonly ToolServer[], disconnected = 0): ToolControl {
  const listed: ControlledServer[] = [...servers]
    .sort((left, right) => left.key.localeCompare(right.key))
    .map((server) => ({
      key: server.key,
      title: server.title,
      signIn: server.signIn === "personal" ? "personal" : "shared",
      disabled: control.disabled[server.key],
      connected: control.connections.filter((connection) => connection.server === server.key).length,
    }));
  return { off: control.off, servers: listed, ...(disconnected ? { disconnected } : {}) };
}

/** Removes sign-ins and says what was removed. Sentry stands for a server that can't be told. */
export function disconnect(control: MockControl, user: string, server?: string): ToolDisconnection {
  const gone = control.connections.filter((held) => held.user === user && (!server || held.server === server));
  control.connections = control.connections.filter((held) => !gone.includes(held));
  return { removed: gone.map((held) => ({ server: held.server, revoked: held.server !== "sentry" })) };
}

/** What the list of servers says about a switch. Only those who may look at the switches learn who pulled it. */
export function stopFor(control: MockControl, key: string, seesAll: boolean): ToolStop | undefined {
  const stop = control.off ?? control.disabled[key];
  if (!stop) return undefined;
  return seesAll ? stop : { at: stop.at, reason: stop.reason };
}
