// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { MoneyFlow } from "@/components/flow";
import { Failovers, Timetable, VerdictSentence } from "@/components/health";
import { SpendRings } from "@/components/sunburst";
import type { HealthReport, UsageSummaryRow } from "@/lib/api/types.gen";
import { verdictOf } from "@/lib/health";
import { emptyUsage } from "@/lib/usage";

vi.mock("next/navigation", () => ({ useSearchParams: () => new URLSearchParams(window.location.search) }));

// A drawing needs a width, and the test browser lays nothing out.
beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      private readonly report: ResizeObserverCallback;
      constructor(report: ResizeObserverCallback) {
        this.report = report;
      }
      observe() {
        this.report([{ contentRect: { width: 900 } } as ResizeObserverEntry], this as unknown as ResizeObserver);
      }
      disconnect() {}
    },
  );
});
afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
});

const row = (key: Record<string, string>, costMicros: number, requests = 1): UsageSummaryRow => ({
  key,
  costMicros,
  requests,
  errors: 0,
  upstreamErrors: 0,
  failovers: 0,
  durationMillis: 0,
  firstByteMillis: 0,
  usage: emptyUsage(),
});

const hrefFor = (conditions: { dimension: string; value: string }[]) =>
  `/search?${conditions.map(({ dimension, value }) => `${dimension}=${value}`).join("&")}`;

const flowRows = [
  row({ client: "claude-code", model: "claude-opus-5-5", upstream: "bedrock" }, 600_000_000, 900),
  row({ client: "claude-code", model: "claude-sonnet-5-5", upstream: "bedrock" }, 390_000_000, 800),
  row({ client: "codex", model: "gpt-6.2-sol", upstream: "foundry-gpt" }, 9_000_000, 40),
  row({ client: "curl", model: "gpt-6.2-sol", upstream: "foundry-gpt" }, 40_000, 2),
];

test("every band and name of the flow is a link, and the arrow keys follow the money", async () => {
  const user = userEvent.setup();
  render(<MoneyFlow rows={flowRows} hrefFor={hrefFor} />);
  const chart = screen.getByRole("group", { name: /^Spend from tools/ });

  // The hairline is there, as a link like every other band.
  const thin = within(chart).getByRole("link", { name: /^curl to gpt-6.2-sol: \$0.04 in 2 requests, <1%/ });
  expect(thin.getAttribute("href")).toBe("/search?client=curl&model=gpt-6.2-sol");
  expect(
    within(chart)
      .getByRole("link", { name: /^provider bedrock: \$990.00/ })
      .getAttribute("href"),
  ).toBe("/search?upstream=bedrock");

  // One stop for the Tab key. From there the arrows move.
  expect(chart.querySelectorAll("[tabindex='0']")).toHaveLength(1);
  (chart.querySelector("[tabindex='0']") as HTMLElement).focus();
  const start = document.activeElement;
  expect(start?.getAttribute("aria-label")).toMatch(/^used with /);
  await user.keyboard("{ArrowRight}");
  const band = document.activeElement?.getAttribute("aria-label") ?? "";
  expect(band).toMatch(/ to /);
  await user.keyboard("{ArrowRight}");
  expect(document.activeElement?.getAttribute("aria-label")).toMatch(/^model /);
  await user.keyboard("{ArrowLeft}{ArrowLeft}");
  expect(document.activeElement).toBe(start);

  // What is focused is read out below, with the same link in words.
  await user.keyboard("{End}");
  const readout = screen.getByText(/of the spend\./).closest("p") as HTMLElement;
  expect(readout.textContent).toContain(document.activeElement?.getAttribute("aria-label")?.split(":")[0].slice(10));
  expect(within(readout).getByRole("link", { name: "See the requests" })).toBeTruthy();
});

test("the flow says when it isn't to scale, and shows the same money as a table", async () => {
  const user = userEvent.setup();
  render(<MoneyFlow rows={flowRows} hrefFor={hrefFor} />);
  expect(screen.getByText(/^To scale: a band twice as high is twice the money\./).textContent).toMatch(
    /3 bands are thinner than a line at this scale/,
  );
  await user.click(screen.getByRole("button", { name: "Logarithmic" }));
  expect(window.location.search).toBe("?bands=log");
  cleanup();
  render(<MoneyFlow rows={flowRows} hrefFor={hrefFor} />);
  expect(screen.getByText("Not to scale.")).toBeTruthy();
  expect(screen.queryByText(/^To scale:/)).toBeNull();

  await user.click(screen.getByRole("button", { name: "Show as a table" }));
  const rows = screen.getAllByRole("row");
  expect(rows).toHaveLength(5);
  expect(rows[1].textContent).toContain("claude-codeclaude-opus-5-5bedrock$600.0060%900");
  expect(within(rows[4]).getByRole("link").getAttribute("href")).toBe(
    "/search?client=curl&model=gpt-6.2-sol&upstream=foundry-gpt",
  );
});

const ringRows = [
  row({ user: "u1", userName: "Eva Example", model: "claude-opus-5-5" }, 500_000_000, 50),
  row({ user: "u1", userName: "Eva Example", model: "gpt-6.2-sol" }, 100_000_000, 10),
  row({ user: "u2", userName: "Max Sample", model: "claude-opus-5-5" }, 300_000_000, 30),
  ...Array.from({ length: 10 }, (_, index) =>
    row({ user: `s${index}`, userName: `Small ${index}`, model: "claude-haiku-5-5" }, 10_000_000, 5),
  ),
];

test("the rings open a slice, list what they show and lead back", async () => {
  const user = userEvent.setup();
  render(<SpendRings rows={ringRows} hrefFor={hrefFor} />);
  const tree = screen.getByRole("tree");
  const items = within(tree).getAllByRole("treeitem");
  expect(
    items.filter((item) => item.getAttribute("aria-level") === "1").map((item) => item.getAttribute("aria-label")),
  ).toEqual([
    "person Eva Example: $600.00, 60% of Everyone. Press Enter to open",
    "person Max Sample: $300.00, 30% of Everyone. Press Enter to open",
    "person 10 smaller people: $100.00, 10% of Everyone. Press Enter to open",
  ]);
  // The list beside the rings carries the same slices, with their amounts and a way to the requests.
  const list = screen.getAllByRole("listitem");
  expect(list.map((item) => item.textContent)).toEqual([
    "Eva Example$600.0060%Requests",
    "Max Sample$300.0030%Requests",
    "10 smaller people$100.0010%Requests",
  ]);
  expect(within(list[0]).getByRole("link").getAttribute("href")).toBe("/search?user=u1");
  expect(within(list[2]).queryByRole("link")).toBeNull();

  // Right goes outward, Enter opens, and the middle leads back.
  items[0].focus();
  await user.keyboard("{ArrowRight}");
  expect(document.activeElement?.getAttribute("aria-label")).toBe("model claude-opus-5-5: $500.00, 50% of Everyone");
  await user.keyboard("{ArrowLeft}{ArrowDown}{ArrowDown}");
  expect(document.activeElement?.getAttribute("aria-label")).toMatch(/^person 10 smaller people/);
  await user.keyboard("{Enter}");
  const opened = within(screen.getByRole("tree")).getAllByRole("treeitem");
  expect(opened.filter((item) => item.getAttribute("aria-level") === "1")).toHaveLength(10);
  expect(screen.getAllByRole("listitem")[0].textContent).toBe("Small 0$10.0010%Requests");
  await user.click(screen.getByRole("button", { name: "Back from 10 smaller people" }));
  expect(screen.getAllByRole("listitem")).toHaveLength(3);

  await user.click(screen.getByRole("button", { name: "Eva Example" }));
  expect(screen.getAllByRole("listitem").map((item) => item.textContent)).toEqual([
    "claude-opus-5-5$500.0083%Requests",
    "gpt-6.2-sol$100.0017%Requests",
  ]);
  expect(within(screen.getAllByRole("listitem")[1]).getByRole("link").getAttribute("href")).toBe(
    "/search?user=u1&model=gpt-6.2-sol",
  );
});

const failed = { gateway: 0, provider: 0, rule: 0, request: 0 };
const report: HealthReport = {
  from: "2026-12-17T10:00:00Z",
  to: "2026-12-17T12:00:00Z",
  stepSeconds: 1_800,
  buckets: [
    {
      start: "2026-12-17T10:00:00Z",
      upstream: "bedrock",
      requests: 40,
      failed,
      attempts: 40,
      failedAttempts: {},
      rescued: 0,
      firstByteP50Millis: 900,
      firstByteP95Millis: 2_000,
    },
    {
      start: "2026-12-17T11:00:00Z",
      upstream: "bedrock",
      requests: 4,
      failed: { ...failed, provider: 4 },
      attempts: 30,
      failedAttempts: { timeout: 30 },
      rescued: 26,
      firstByteP50Millis: 0,
      firstByteP95Millis: 0,
    },
    {
      start: "2026-12-17T11:00:00Z",
      upstream: "foundry-claude",
      requests: 26,
      failed,
      attempts: 30,
      failedAttempts: { timeout: 4 },
      rescued: 0,
      firstByteP50Millis: 1_500,
      firstByteP95Millis: 4_000,
    },
    {
      start: "2026-12-17T11:30:00Z",
      upstream: "",
      requests: 3,
      failed: { ...failed, rule: 2, gateway: 1 },
      attempts: 0,
      failedAttempts: {},
      rescued: 0,
      firstByteP50Millis: 0,
      firstByteP95Millis: 0,
    },
  ],
  failovers: [
    {
      model: "claude-opus-5-5",
      from: "bedrock",
      to: "foundry-claude",
      kind: "timeout",
      requests: 20,
      lostMillis: 200_000,
    },
    {
      model: "claude-opus-5-5",
      from: "bedrock",
      to: "foundry-claude",
      kind: "server_error",
      requests: 6,
      lostMillis: 1_800,
    },
    { model: "claude-opus-5-5", from: "bedrock", to: "", kind: "timeout", requests: 4, lostMillis: 80_000 },
  ],
  breaks: [],
};

test("the verdict names the side, and the timetable leads from a column to its requests", async () => {
  const user = userEvent.setup();
  const now = Date.parse(report.to);
  render(<VerdictSentence verdict={verdictOf(report)} span="the last 2 hours" now={now} />);
  expect(document.body.textContent).toContain(
    "In the last 2 hours 7 of 73 requests failed, which is 10%. 1 failed inside the gateway, which is yours to fix. 4 failed at a provider. The other 2 were turned away as intended",
  );
  expect(document.body.textContent).toContain(
    "bedrock had the most trouble: 30 calls to it failed, most because it didn't answer in time",
  );
  expect(document.body.textContent).toContain("made up for 26 of them");
  cleanup();

  let picked: number | undefined;
  const view = () => (
    <Timetable
      report={report}
      providers={["bedrock", "foundry-claude", "idle"]}
      now={now}
      stateOf={() => null}
      pick={{
        picked,
        point: () => undefined,
        press: (index) => {
          picked = index === picked ? undefined : index;
        },
      }}
    />
  );
  const { rerender } = render(view());
  const readout = () => document.querySelector("[aria-live='polite']") as HTMLElement;
  expect(readout().textContent).toContain(
    "The whole time: 73 requests, 7 failed: 1 inside the gateway, 4 at a provider, 2 stopped by a rule.",
  );
  expect(readout().textContent).toContain(
    "bedrock: 30 of 70 calls failed, most because it didn't answer in time. The gateway made up for 26.",
  );
  expect(screen.getByText("idle").closest("div")?.parentElement?.textContent).toContain("no calls");

  // The keyboard chooses a stretch of time, and its failures link to their requests.
  const slider = screen.getByRole("slider");
  slider.focus();
  await user.keyboard("{ArrowLeft}");
  expect(picked).toBe(3);
  rerender(view());
  expect(slider.getAttribute("aria-valuetext")).toBe("12:30 to 13:00: 3 requests, 3 failed");
  const link = within(readout()).getByRole("link", { name: "1 inside the gateway" });
  expect(decodeURIComponent(link.getAttribute("href") ?? "")).toBe(
    '/search?q=side == "gateway" && started >= datetime("2026-12-17T11:30:00.000Z") && started < datetime("2026-12-17T12:00:00.000Z")&scope=all',
  );
  fireEvent.keyDown(slider, { key: "Escape" });
  expect(picked).toBeUndefined();
});

test("requests that changed provider are listed by the way they took", () => {
  render(<Failovers report={report} />);
  expect(document.body.textContent).toContain("26 requests were answered although the first call failed");
  expect(document.body.textContent).toContain("4 found no provider that answered and failed.");
  const rows = screen.getAllByRole("listitem");
  expect(rows).toHaveLength(2);
  expect(rows[0].textContent).toContain("bedrocktofoundry-claude");
  expect(rows[0].textContent).toContain("Mostly because bedrock didn't answer in time. It cost 7.8 s each.");
  expect(rows[1].textContent).toContain("nowhere");
  expect(decodeURIComponent(within(rows[1]).getByRole("link").getAttribute("href") ?? "")).toContain(
    'model == "claude-opus-5-5" && "bedrock" in tried && attempts > 1 && error',
  );
});
