import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { exportedPath, hasFoldedLength, pathMarker } from "../scripts/base-path";

test("the build notices a path that is cut off by a number", () => {
  expect(hasFoldedLength(`b=b.slice(${exportedPath.length});`)).toBe(true);
  expect(hasFoldedLength(`b=b.slice(c.length);d=d.slice(3)`)).toBe(false);
});

test("the gateway replaces the text that the build writes", () => {
  expect(readFileSync(join(import.meta.dirname, "../asset.go"), "utf8")).toContain(`pathMarker = "${pathMarker}"`);
});
