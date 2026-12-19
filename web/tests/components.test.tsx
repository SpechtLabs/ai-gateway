// @vitest-environment jsdom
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

const now = Date.parse("2026-12-17T12:00:00Z");

beforeEach(() => {
  vi.stubGlobal("fetch", async () => new Response('{"items":[{"name":"claude-opus-5-5","displayName":"Opus"}]}'));
});
afterEach(cleanup);

test("budgets say how much is left and when they reset", () => {
  render(
    <Budgets
      now={now}
      budgets={[
        { name: "weekly", spentMicros: 41_200_000, limitMicros: 150_000_000, resetsAt: "2026-12-17T15:00:00Z" },
        { name: "fable", models: "fable", spentMicros: 40_100_000, limitMicros: 40_000_000 },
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

test("the filter completes with the keyboard and reports valid queries", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<FilterBar value="" onChange={onChange} />);
  const input = screen.getByRole("combobox");

  await user.type(input, "mo{ArrowDown}{Enter}");
  expect(input).toHaveProperty("value", "model:");
  expect(onChange).not.toHaveBeenCalled();

  await user.type(input, "op{ArrowDown}{Enter}");
  expect(onChange).toHaveBeenLastCalledWith("model:claude-opus-5-5");
});

test("the filter explains what is wrong and doesn't report it", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<FilterBar value="" onChange={onChange} />);
  const input = screen.getByRole("combobox");

  await user.type(input, "cost:1");
  expect(screen.queryByRole("alert")).toBeNull();
  await user.keyboard("{Enter}");
  expect(screen.getByRole("alert").textContent).toContain("such as >1");
  expect(input.getAttribute("aria-invalid")).toBe("true");
  expect(onChange).not.toHaveBeenCalled();
});

test("a request opens to show its details", async () => {
  const user = userEvent.setup();
  const { body } = createMock(() => now)({
    method: "GET",
    url: new URL("http://localhost/api/v1/usage/events?q=status:error&limit=1"),
    cookies: {},
    csrf: false,
    body: {},
  });
  const [event] = (body as { items: UsageEvent[] }).items;
  render(<RequestTable events={[event]} now={now} />);

  expect(screen.queryByText(event.requestId)).toBeNull();
  await user.click(screen.getByRole("button", { name: /Details/ }));
  expect(screen.getByText(event.requestId)).toBeTruthy();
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
