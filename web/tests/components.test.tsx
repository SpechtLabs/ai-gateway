// @vitest-environment happy-dom
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { ActionDialog } from "@/components/action-dialog";
import { Budgets } from "@/components/budgets";
import { FilterBar } from "@/components/filter-bar";
import { RequestTable } from "@/components/request-table";
import { UsageTable } from "@/components/usage-table";
import { ApiError } from "@/lib/api/client";
import type { UsageEvent } from "@/lib/api/types.gen";
import { emptyUsage } from "@/lib/usage";
import { createMock } from "../mock/api";
import { properties } from "../mock/filter";

const now = Date.parse("2026-12-17T12:00:00Z");

beforeEach(() => {
  vi.stubGlobal("fetch", async (path: string) =>
    path.includes("filter/properties")
      ? new Response(JSON.stringify({ items: properties }))
      : new Response('{"items":[{"name":"claude-opus-5-5","displayName":"Opus"}]}'),
  );
});
afterEach(cleanup);

test("budgets say how much is left and when they reset", () => {
  render(
    <Budgets
      now={now}
      budgets={[
        { name: "weekly", spentMicros: 41_200_000, limitMicros: 150_000_000, resetsAt: "2026-12-17T15:00:00Z" },
        { name: "fable", models: ["claude-fable-*"], spentMicros: 40_100_000, limitMicros: 40_000_000 },
        { name: "blocked", spentMicros: 0, limitMicros: 0 },
        { name: "free", spentMicros: 5_000_000, limitMicros: 0, unlimited: true },
      ]}
    />,
  );
  const rows = screen.getAllByRole("listitem");
  expect(rows[0].textContent).toContain("$41.20 of $150");
  expect(rows[0].textContent).toContain("Resets 16:00, in 3h 00m");
  expect(within(rows[0]).getByRole("meter").getAttribute("aria-valuetext")).toBe("27% used");
  expect(rows[1].textContent).toContain("Used up");
  expect(rows[2].textContent).toContain("Used up");
  expect(rows[3].textContent).toContain("doesn't limit you");
});

test("the filter completes with the keyboard and reports the filter", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<FilterBar value="" onChange={onChange} />);
  const input = screen.getByRole("combobox");
  await user.click(input);
  await screen.findByRole("option", { name: /^model/ });

  await user.type(input, "mo{ArrowDown}{Enter}");
  expect(input).toHaveProperty("value", "model ");
  await user.type(input, "co{ArrowDown}{Enter}");
  expect(input).toHaveProperty("value", "model contains ");
  expect(onChange).not.toHaveBeenCalled();

  await user.type(input, "op{ArrowDown}{Enter}");
  expect(onChange).toHaveBeenLastCalledWith('model contains "claude-opus-5-5"');

  // The caret moves behind the chosen value on the next frame.
  await new Promise((done) => setTimeout(done, 40));
  await user.type(input, "&& error{Enter}");
  expect(onChange).toHaveBeenLastCalledWith('model contains "claude-opus-5-5" && error');
});

test("the filter shows what the server says is wrong, until it is edited", async () => {
  const user = userEvent.setup();
  const problem = new ApiError(400, "Filter included an orphaned '='.", ["Use the '==' operator."]);
  render(<FilterBar value={'model = "opus"'} onChange={vi.fn()} problem={problem} />);
  const input = screen.getByRole("combobox");

  expect(screen.getByRole("alert").textContent).toContain("Use the '==' operator.");
  expect(input.getAttribute("aria-invalid")).toBe("true");

  await user.type(input, "{Backspace}");
  expect(screen.queryByRole("alert")).toBeNull();
});

test("a request opens to show its details", async () => {
  const user = userEvent.setup();
  const { body } = createMock(() => now)({
    method: "GET",
    url: new URL("http://localhost/api/v1/usage/events?q=error&limit=1"),
    cookies: {},
    csrf: false,
    body: {},
  });
  const [event] = (body as { items: UsageEvent[] }).items;
  render(<RequestTable events={[event]} now={now} />);

  expect(screen.queryByTitle(event.requestId)).toBeNull();
  await user.click(screen.getByRole("button", { name: /Details/ }));
  // The ID is on one line, in two parts, so that its end survives a narrow column.
  expect(screen.getByTitle(event.requestId).textContent).toBe(event.requestId);
});

test("a dialog stays open with the error when the change fails", async () => {
  const user = userEvent.setup();
  const run = vi
    .fn()
    .mockRejectedValueOnce(new ApiError(503, "Not now.", ["Try later."]))
    .mockResolvedValueOnce(undefined);
  const onDone = vi.fn();
  render(
    <ActionDialog trigger="Block" title="Block Eva" action="Block now" run={run} onDone={onDone}>
      <p>Sure?</p>
    </ActionDialog>,
  );

  await user.click(screen.getByRole("button", { name: "Block" }));
  await user.click(await screen.findByRole("button", { name: "Block now" }));
  expect((await screen.findByRole("alert")).textContent).toContain("Try later.");
  expect(onDone).not.toHaveBeenCalled();

  await user.click(screen.getByRole("button", { name: "Block now" }));
  await vi.waitFor(() => expect(onDone).toHaveBeenCalledOnce());
});

test("a share counts everything, also what the table leaves out", () => {
  const total = { key: "eva", requests: 1, errors: 0, costMicros: 10, usage: emptyUsage() };
  render(<UsageTable label="User" totals={[total]} allMicros={40} name={({ key }) => key} />);
  expect(screen.getByRole("row", { name: /eva/ }).textContent).toContain("25%");
});
