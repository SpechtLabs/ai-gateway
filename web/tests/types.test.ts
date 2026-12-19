import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
import { generate, generatedFile } from "../scripts/gen-types";

test("the TypeScript types match api/v1alpha1", () => {
  // Run `mise run web:types` when this fails.
  expect(readFileSync(generatedFile, "utf8")).toBe(generate());
});
