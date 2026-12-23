import type { ClientAuthorization, ClientGrant } from "@/lib/api/types.gen";

export function authorizationPath(id: string): string {
  return `/api/v1/mcp/authorizations/${encodeURIComponent(id)}`;
}

export function grantPath(id: string): string {
  return `/api/v1/mcp/clients/${encodeURIComponent(id)}`;
}

/** How long a yes lasts, in the words of the consent page. */
export function lasting(asked: Pick<ClientAuthorization, "days" | "hours">): string {
  if (asked.hours) return asked.hours === 1 ? "1 hour" : `${asked.hours} hours`;
  const days = asked.days ?? 0;
  return days === 1 ? "1 day" : `${days} days`;
}

/**
 * What the gateway knows about the program. Only an administrator's entry
 * and a page the program publishes vouch for a name: a program that
 * registered itself may call itself anything.
 */
export function vouching(asked: Pick<ClientAuthorization, "known" | "clientId">): { text: string; trusted: boolean } {
  if (asked.known === "entered") return { text: "An administrator of this gateway added it.", trusted: true };
  if (asked.known === "document") {
    return { text: `It describes itself at ${hostOf(asked.clientId)}, and the gateway read that page.`, trusted: true };
  }
  return { text: "It registered itself with this name. Nobody checked the name.", trusted: false };
}

function hostOf(address?: string): string {
  try {
    return new URL(address ?? "").host;
  } catch {
    return "its own address";
  }
}

/** Where the browser goes with the answer, as a whole sentence. */
export function destination(redirectTo?: string): string {
  if (!redirectTo || redirectTo === "this computer") return "To the program, on this computer.";
  if (redirectTo.startsWith("the app")) return `To ${redirectTo}.`;
  return `To ${redirectTo}, a website.`;
}

/** True if the answer leaves this computer for a website, which is worth a second look. */
export function leavesComputer(redirectTo?: string): boolean {
  return Boolean(redirectTo) && redirectTo !== "this computer" && !redirectTo?.startsWith("the app");
}

/** Programs that end soonest come last: the ones in use are on top. */
export function sortedGrants(grants: readonly ClientGrant[]): ClientGrant[] {
  return [...grants].sort(
    (left, right) => right.usedAt.localeCompare(left.usedAt) || left.client.localeCompare(right.client),
  );
}
