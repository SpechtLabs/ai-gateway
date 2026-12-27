export interface Destination {
  href: string;
  label: string;
  /** What the page is for, in the header. */
  about: string;
  /** Pressed after g. */
  key: string;
  group: "You" | "Organization" | "Platform";
  admin?: boolean;
}

export const destinations: readonly Destination[] = [
  {
    href: "/",
    label: "Overview",
    about: "What you have left and what you spent",
    key: "o",
    group: "You",
  },
  {
    href: "/sessions",
    label: "Sessions",
    about: "Conversations, their requests, and what each cost",
    key: "s",
    group: "You",
  },
  {
    href: "/models",
    label: "Models",
    about: "What you can use, and what it costs",
    key: "m",
    group: "You",
  },
  {
    href: "/tools",
    label: "Tools",
    about: "MCP servers your agent can use, and your sign-ins there",
    key: "t",
    group: "You",
  },
  {
    href: "/connect",
    label: "Connect",
    about: "Set up Claude Code, Codex and your own code",
    key: "k",
    group: "You",
  },
  {
    href: "/admin/usage",
    label: "Spending",
    about: "What everyone spent, and on what",
    key: "a",
    group: "Organization",
    admin: true,
  },
  {
    href: "/admin/users",
    label: "People",
    about: "People, their budgets and blocks",
    key: "u",
    group: "Organization",
    admin: true,
  },
  {
    href: "/admin/groups",
    label: "Groups",
    about: "Groups that rules can name, and who is in them",
    key: "p",
    group: "Organization",
    admin: true,
  },
  {
    href: "/admin/grants",
    label: "Grants",
    about: "Extra money for one person",
    key: "g",
    group: "Organization",
    admin: true,
  },
  {
    href: "/admin/upstreams",
    label: "Providers",
    about: "Which providers answer, and how full their quotas are",
    key: "h",
    group: "Platform",
    admin: true,
  },
  {
    href: "/admin/config",
    label: "Configuration",
    about: "What the gateway loaded",
    key: "c",
    group: "Platform",
    admin: true,
  },
  {
    href: "/admin/shadow",
    label: "Shadow runs",
    about: "Candidates compared with live",
    key: "r",
    group: "Platform",
    admin: true,
  },
  {
    href: "/admin/audit",
    label: "Audit log",
    about: "What admins changed",
    key: "l",
    group: "Platform",
    admin: true,
  },
];

export const groups = ["You", "Organization", "Platform"] as const;

/** The prefix of every page, `basePath` in next.config.ts. */
export const basePath = process.env.UI_BASE_PATH ?? "/ui";

export const signedOutPath = "/signed-out";

export function isCurrent(destination: Destination, path: string): boolean {
  return destination.href === "/" ? path === "/" : path === destination.href || path.startsWith(`${destination.href}/`);
}

export function sessionHref(id: string): string {
  return `/sessions/view?id=${encodeURIComponent(id)}`;
}

export function userHref(id: string): string {
  return `/admin/users/view?id=${encodeURIComponent(id)}`;
}

/** Takes the ID, the external ID or the name. A role from a token can contain a slash. */
export function groupHref(id: string): string {
  return `/admin/groups/view?id=${encodeURIComponent(id)}`;
}

/** The configuration page with the line of one place marked, such as `budgets.weekly`. */
export function configHref(place: string): string {
  return `/admin/config?at=${encodeURIComponent(place)}`;
}

/** The guide for sending users and groups from the identity provider. */
export const provisioningGuide =
  "https://github.com/SpechtLabs/ai-gateway/blob/main/docs/guides/provision-users-and-groups.md";

/** Single requests that match a filter, which the Sessions page lists. */
export function searchHref(filter: string, scope?: string): string {
  return `/sessions?show=requests&q=${encodeURIComponent(filter)}${scope === "all" ? "&scope=all" : ""}`;
}

/** One request by its ID. */
export function requestHref(id: string, scope?: string): string {
  return searchHref(`request == "${id}"`, scope);
}

export function sessionsHref(filter: string, scope?: string): string {
  return `/sessions?q=${encodeURIComponent(filter)}${scope === "all" ? "&scope=all" : ""}`;
}

export function modelHref(name: string): string {
  return `/models/view?name=${encodeURIComponent(name)}`;
}
