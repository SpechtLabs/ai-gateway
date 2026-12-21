import { createHash } from "node:crypto";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import type { NextConfig } from "next";
import { PHASE_DEVELOPMENT_SERVER } from "next/constants";
import { exportedPath, uiPath } from "./scripts/base-path";

/** The same sources give the same ID, so that builds can be repeated. */
function sourceHash(): string {
  const root = import.meta.dirname;
  const hash = createHash("sha256");
  const files = readdirSync(join(root, "src"), { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile())
    .map((entry) => join(entry.parentPath, entry.name));
  for (const file of [...files.sort(), join(root, "bun.lock"), join(root, "next.config.ts")]) {
    hash.update(readFileSync(file));
  }
  return hash.digest("hex").slice(0, 20);
}

export default function config(phase: string): NextConfig {
  // The UI lives under a prefix, so that one address can serve it next to the
  // inference API. The Go side strips it: pkg/adminapi.UIPath. What comes
  // before it is only known when the gateway starts, see scripts/base-path.ts.
  const basePath = phase === PHASE_DEVELOPMENT_SERVER ? uiPath : exportedPath;
  const shared: NextConfig = {
    reactStrictMode: true,
    basePath,
    env: { UI_BASE_PATH: basePath },
    poweredByHeader: false,
    devIndicators: false,
    // Either of these makes Next.js write an AGENTS.md next to this file.
    agentRules: false,
    experimental: { agentUpgrade: false },
  };

  if (phase === PHASE_DEVELOPMENT_SERVER) {
    // The browser sees one origin, like in production.
    const api = process.env.AIGW_API ?? "http://127.0.0.1:4101";
    return {
      ...shared,
      rewrites: async () => [
        { source: "/api/:path*", destination: `${api}/api/:path*`, basePath: false },
        { source: "/auth/:path*", destination: `${api}/auth/:path*`, basePath: false },
      ],
    };
  }
  return { ...shared, output: "export", generateBuildId: sourceHash };
}
