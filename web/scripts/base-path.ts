/** Where the UI is on the gateway's address. */
export const uiPath = "/ui";

/**
 * Stands for the path in front of `/ui`, such as `/aigw` behind a proxy that
 * serves the gateway below a path. Next.js wants to know it when it builds,
 * and the gateway knows it when it starts, so web/asset.go replaces this text
 * in every file. Keep it the same as `pathMarker` there.
 */
export const pathMarker = "/aigw-path-in-front-of-the-web-ui-goes-here";

export const exportedPath = pathMarker + uiPath;

/**
 * Whether a script cuts the path off by a number. The bundler did that for a
 * short path, and the number is wrong once the marker is replaced.
 */
export function hasFoldedLength(script: string): boolean {
  return new RegExp(`\\.(slice|substring|substr)\\(${exportedPath.length}\\)`).test(script);
}
