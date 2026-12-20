// @vitest-environment happy-dom
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { ModelView } from "@/views/model";
import { ModelsView } from "@/views/models";
import { createMock } from "../mock/api";

vi.mock("next/navigation", () => ({ useSearchParams: () => new URLSearchParams(window.location.search) }));

const now = Date.parse("2026-12-17T12:00:00Z");

// The views ask the mock gateway, as they do in development.
beforeEach(() => {
  const mock = createMock(() => now);
  vi.stubGlobal("fetch", async (path: string) => {
    const answer = mock({
      method: "GET",
      url: new URL(path, "http://gateway.test"),
      cookies: {},
      csrf: false,
      body: {},
    });
    return new Response(JSON.stringify(answer.body ?? {}), { status: answer.status });
  });
});
afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
});

test("an alias that is listed is one line that leads to its model", async () => {
  render(<ModelsView />);
  const alias = (await screen.findByText("sonnet")).closest("tr") as HTMLElement;
  expect(alias.textContent).toBe("sonnetanother name for Claude Sonnet 5.5");
  expect(within(alias).getByRole("link").getAttribute("href")).toBe("/models/view?name=claude-sonnet-5-5");
  // Price, size and state are those of the model, and its own row has them.
  expect(alias.querySelectorAll("td")).toHaveLength(1);
  const model = screen
    .getAllByRole("link", { name: "Claude Sonnet 5.5" })
    .map((link) => link.closest("tr") as HTMLElement)
    .find((row) => row !== alias) as HTMLElement;
  expect(model.textContent).toContain("$3");
  expect(model.textContent).toContain("Available");
});

test("opening an alias shows the model behind it and says so", async () => {
  window.history.replaceState(null, "", "/models/view?name=sonnet");
  render(<ModelView />);
  expect((await screen.findByRole("heading", { level: 1 })).textContent).toContain("Claude Sonnet 5.5");
  expect(screen.getByText(/is another name for this model/).textContent).toBe("sonnet is another name for this model.");
  cleanup();

  // The model under its own name has no such line.
  window.history.replaceState(null, "", "/models/view?name=claude-sonnet-5-5");
  render(<ModelView />);
  await screen.findByRole("heading", { level: 1 });
  expect(screen.queryByText(/is another name for this model/)).toBeNull();
});
