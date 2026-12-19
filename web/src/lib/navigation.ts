import {
  Boxes,
  Cable,
  ChartColumn,
  FileCode,
  FlaskConical,
  HandCoins,
  LayoutDashboard,
  type LucideIcon,
  MessagesSquare,
  ScrollText,
  Search,
  Server,
  Users,
} from "lucide-react";

export interface Destination {
  href: string;
  label: string;
  /** What the page is for, in the header. */
  about: string;
  icon: LucideIcon;
  /** Pressed after g. */
  key: string;
  group: "You" | "Organization" | "Platform";
  admin?: boolean;
}

export const destinations: readonly Destination[] = [
  {
    href: "/",
    label: "Overview",
    about: "Your budgets and what you spent",
    icon: LayoutDashboard,
    key: "o",
    group: "You",
  },
  {
    href: "/sessions",
    label: "Sessions",
    about: "Conversations and what each cost",
    icon: MessagesSquare,
    key: "s",
    group: "You",
  },
  { href: "/search", label: "Requests", about: "Every request, with a filter", icon: Search, key: "f", group: "You" },
  {
    href: "/models",
    label: "Models",
    about: "What you can use, and what it costs",
    icon: Boxes,
    key: "m",
    group: "You",
  },
  {
    href: "/connect",
    label: "Connect",
    about: "Set up Claude Code, Codex and your own code",
    icon: Cable,
    key: "k",
    group: "You",
  },
  {
    href: "/admin/usage",
    label: "Usage",
    about: "Spend of everyone",
    icon: ChartColumn,
    key: "a",
    group: "Organization",
    admin: true,
  },
  {
    href: "/admin/users",
    label: "Users",
    about: "People, their budgets and blocks",
    icon: Users,
    key: "u",
    group: "Organization",
    admin: true,
  },
  {
    href: "/admin/grants",
    label: "Grants",
    about: "Extra money for one person",
    icon: HandCoins,
    key: "g",
    group: "Organization",
    admin: true,
  },
  {
    href: "/admin/upstreams",
    label: "Upstreams",
    about: "Health and quota of the providers",
    icon: Server,
    key: "h",
    group: "Platform",
    admin: true,
  },
  {
    href: "/admin/config",
    label: "Config",
    about: "The loaded configuration",
    icon: FileCode,
    key: "c",
    group: "Platform",
    admin: true,
  },
  {
    href: "/admin/shadow",
    label: "Shadow runs",
    about: "Candidates compared with live",
    icon: FlaskConical,
    key: "r",
    group: "Platform",
    admin: true,
  },
  {
    href: "/admin/audit",
    label: "Audit log",
    about: "What admins changed",
    icon: ScrollText,
    key: "l",
    group: "Platform",
    admin: true,
  },
];

export const groups = ["You", "Organization", "Platform"] as const;

/** The prefix of every page. It matches `basePath` in next.config.ts. */
export const basePath = "/ui";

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

export function searchHref(filter: string, scope?: string): string {
  return `/search?q=${encodeURIComponent(filter)}${scope === "all" ? "&scope=all" : ""}`;
}

export function sessionsHref(filter: string, scope?: string): string {
  return `/sessions?q=${encodeURIComponent(filter)}${scope === "all" ? "&scope=all" : ""}`;
}

export function modelHref(name: string): string {
  return `/models/view?name=${encodeURIComponent(name)}`;
}
