export interface Destination {
  href: string;
  label: string;
  /** Pressed after g. */
  key: string;
  admin?: boolean;
}

export const destinations: readonly Destination[] = [
  { href: "/", label: "Overview", key: "o" },
  { href: "/sessions", label: "Sessions", key: "s" },
  { href: "/search", label: "Search", key: "f" },
  { href: "/admin/usage", label: "Usage", key: "a", admin: true },
  { href: "/admin/users", label: "Users", key: "u", admin: true },
  { href: "/admin/grants", label: "Grants", key: "g", admin: true },
  { href: "/admin/upstreams", label: "Upstreams", key: "h", admin: true },
  { href: "/admin/config", label: "Config", key: "c", admin: true },
  { href: "/admin/audit", label: "Audit log", key: "l", admin: true },
  { href: "/admin/shadow", label: "Shadow runs", key: "r", admin: true },
];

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

export function searchHref(query: string, scope?: string): string {
  return `/search?q=${encodeURIComponent(query)}${scope === "all" ? "&scope=all" : ""}`;
}
