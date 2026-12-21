// Loaded only by `bun test` (see bunfig.toml). Under bun's own runner the
// tests have no page to render into, and times are formatted in the
// machine's time zone instead of the one vitest.config.ts sets, so three of
// them fail on a machine that isn't in Central European Time.
console.error("These tests run with vitest. Use `mise run web:check`, or `bun run test` in web/.");
process.exit(1);
