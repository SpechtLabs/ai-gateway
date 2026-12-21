import { join } from "node:path";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react()],
  resolve: { alias: { "@": join(import.meta.dirname, "src") } },
  test: {
    include: ["tests/**/*.test.{ts,tsx}"],
    // Formatting depends on the timezone, so the tests choose one.
    env: { TZ: "Europe/Berlin" },
    // `mise run check` runs every check at once, and the slowest page test
    // then takes longer than the default of 5 seconds.
    testTimeout: 30_000,
    restoreMocks: true,
    unstubGlobals: true,
  },
});
