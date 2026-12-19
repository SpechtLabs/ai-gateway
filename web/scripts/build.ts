// Builds the static export into out/, which web/embed.go puts into the binary.
import { spawnSync } from "node:child_process";
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const out = join(import.meta.dirname, "../out");

const { status } = spawnSync("next", ["build"], {
  stdio: "inherit",
  env: { ...process.env, NEXT_TELEMETRY_DISABLED: "1" },
});

// Next.js empties the directory. Git and the embed directive need this file,
// also after a build that failed.
writeFileSync(join(out, ".gitkeep"), "");
if (status !== 0) process.exit(status ?? 1);

// The Content-Security-Policy allows inline scripts by hash, but no inline
// styles. Better to fail here than to ship a page without its layout.
const broken = readdirSync(out, { recursive: true, encoding: "utf8" })
  .filter((name) => name.endsWith(".html"))
  .filter((name) => /<style[\s>]|<[a-z][^>]*\sstyle=/.test(readFileSync(join(out, name), "utf8")));
if (broken.length) {
  console.error(
    `These pages contain inline styles, which the gateway's Content-Security-Policy blocks: ${broken.join(", ")}`,
  );
  console.error("Use a class instead, or set the style after the page has loaded.");
  process.exit(1);
}
