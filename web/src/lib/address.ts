import { basePath } from "@/lib/navigation";

/**
 * The path in front of everything the gateway serves. It is empty unless a
 * proxy serves the gateway below a path, such as `/aigw`.
 */
export const pathPrefix = basePath.replace(/\/ui$/, "");

/** Where a browser signs in, and then comes back to the page. */
export function signInHref(back: string): string {
  return `${pathPrefix}/auth/login?return=${back}`;
}
