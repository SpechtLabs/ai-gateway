import type {
  ControlledServer,
  PersonConnection,
  ToolControl,
  ToolDisconnection,
  ToolSession,
} from "@/lib/api/types.gen";

export const controlPath = "/api/v1/mcp/control";
export const offPath = "/api/v1/mcp/control/off";
export const sessionsPath = "/api/v1/mcp/sessions";
export const endingsPath = "/api/v1/mcp/sessions/endings";
export const disconnectionsPath = "/api/v1/mcp/disconnections";

export function disabledPath(key: string): string {
  return `/api/v1/mcp/servers/${encodeURIComponent(key)}/disabled`;
}

export function connectionsPath(key: string): string {
  return `/api/v1/mcp/connections?server=${encodeURIComponent(key)}`;
}

/** What an admin types before everything goes off. Typing it is the pause a second click doesn't give. */
export const offPhrase = "switch off";

/** Whether what was typed is the phrase: case and spaces around it don't matter, so pasting works. */
export function typedOff(text: string): boolean {
  return text.trim().toLowerCase() === offPhrase;
}

function plural(count: number, one: string, many: string): string {
  return count === 1 ? `1 ${one}` : `${count} ${many}`;
}

/** The sentence that answers the page: can people reach their servers? */
export function controlLead(control: ToolControl): string {
  const total = control.servers.length;
  if (control.off) return "MCP is switched off. Nobody reaches a server through the gateway.";
  if (total === 0) return "This gateway has no MCP servers.";
  const off = control.servers.filter((server) => server.disabled);
  if (off.length === 0) return total === 1 ? "The server is on." : `All ${total} servers are on.`;
  if (off.length === 1)
    return `${off[0].title} is switched off. ${total === 2 ? "The other server is on." : `The other ${total - 1} are on.`}`;
  return `${off.length} of ${total} servers are switched off.`;
}

/** How many people lose their sign-in if a server is switched off with all of them removed. */
export function signedIn(server: ControlledServer): string {
  if (server.signIn !== "personal") return "Nobody signs in here themselves";
  if (server.connected === 0) return "Nobody is signed in";
  return `${plural(server.connected, "person is", "people are")} signed in`;
}

/** A session that still gets calls comes before one that was ended; within each, the newest call first. */
export function sortedSessions(sessions: readonly ToolSession[]): ToolSession[] {
  return [...sessions].sort(
    (left, right) => Number(Boolean(left.ended)) - Number(Boolean(right.ended)) || right.last.localeCompare(left.last),
  );
}

/** What a session did, in a sentence. */
export function sessionSentence(session: ToolSession): string {
  const calls = plural(session.calls, "call", "calls");
  if (session.denied === 0) return `${calls}, none refused`;
  if (session.denied === session.calls) return `${calls}, all refused`;
  return `${calls}, ${session.denied} refused`;
}

/** What cutting a person off did: the sign-ins a server confirmed, and the ones it didn't. */
export function disconnectionSentences(
  done: ToolDisconnection,
  name: string,
  title: (key: string) => string,
): string[] {
  const lines = [`Every replica closes what ${name} has open within 2 seconds.`];
  if (done.removed.length === 0) return [...lines, "They had no sign-in to delete."];
  const told = done.removed.filter((gone) => gone.revoked).map((gone) => title(gone.server));
  const silent = done.removed.filter((gone) => !gone.revoked).map((gone) => title(gone.server));
  if (told.length) {
    lines.push(
      `The gateway deleted their sign-in at ${list(told)}, and ${told.length === 1 ? "the server" : "each server"} confirmed that it no longer accepts it.`,
    );
  }
  if (silent.length) {
    lines.push(
      `The gateway deleted their sign-in at ${list(silent)}. ${silent.length === 1 ? "That server" : "Those servers"} did not confirm: their consent still stands there, and only they can remove it.`,
    );
  }
  return lines;
}

/** Names in a sentence: "A", "A and B", "A, B and C". */
export function list(names: readonly string[]): string {
  if (names.length <= 1) return names.join("");
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
}

/** What is switched off comes first: it is what somebody came to look at. Then by name. */
export function sortedServers(servers: readonly ControlledServer[]): ControlledServer[] {
  return [...servers].sort(
    (left, right) =>
      Number(Boolean(right.disabled)) - Number(Boolean(left.disabled)) || left.title.localeCompare(right.title),
  );
}

/** How many people a server's list shows before it is asked for the rest. */
export const peopleAtOnce = 12;

/** The people whose name or ID has the text in it. */
export function matchingPeople(people: readonly PersonConnection[], text: string): PersonConnection[] {
  const wanted = text.trim().toLowerCase();
  if (!wanted) return [...people];
  return people.filter(
    (person) => person.user.toLowerCase().includes(wanted) || person.userName?.toLowerCase().includes(wanted),
  );
}
