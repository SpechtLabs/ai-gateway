// Takes a picture of every page, in both themes and at two widths, so that a
// change to the design can be looked at before it ships.
//
//   bun x playwright install chromium   once
//   mise run web:dev                        in another terminal
//   bun scripts/shots.ts [directory] [only]
//
// `only` is a part of a picture's name, such as "models" or "phone".
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { type BrowserContext, chromium, type Page } from "playwright";
import { codexSession, codexSessionWithoutAgents } from "../mock/data.ts";

const base = process.env.SHOTS_URL ?? "http://127.0.0.1:4100";
const directory = process.argv[2] ?? join(import.meta.dirname, "../.shots");
const only = process.argv[3];

interface Shot {
  name: string;
  path: string;
  /** Cookies of the mock API, as in the README. */
  cookies?: Record<string, string>;
  /** Something to do before the picture. */
  act?: "palette" | "help" | "open-row" | "account" | "menu" | "focus";
  /** Anything else to do before the picture, such as pointing at a part of a chart. */
  prepare?: (page: Page) => Promise<void>;
  /** Only this part of the page goes into the picture. */
  clip?: string;
}

const flow = "svg[aria-label^='Spend from tools']";
const rings = "svg[role='tree']";
const section = (title: string) => `section:has(h2:text-is("${title}"))`;
const flowSection = section("Where the money went");
const ringsSection = section("Who spent it, and on what");

const opened = 'tr:has(h4:text-is("Why it went here"))';
async function openRow(page: Page): Promise<void> {
  await page.locator("[data-row-target]").first().click();
  await page.getByText("Why it went here").waitFor();
  await page.waitForLoadState("networkidle");
}

const gitHub = (page: Page) => page.locator("li", { hasText: "GitHub" });

/** The mock remembers a disconnect, and the pictures before it need GitHub connected. */
async function connectGitHub(page: Page): Promise<void> {
  await page.evaluate(() =>
    fetch("/api/v1/mcp/servers/github/connection", { method: "POST", headers: { "X-Aigw-Csrf": "1" } }),
  );
  await page.reload();
  await gitHub(page).getByText("Connected", { exact: true }).waitFor();
}

const shots: Shot[] = [
  { name: "overview", path: "/" },
  { name: "overview-empty", path: "/", cookies: { mock_empty: "1" } },
  { name: "overview-failed", path: "/", cookies: { mock_fail: "/api/v1/usage" } },
  { name: "sessions", path: "/sessions" },
  { name: "session", path: "/sessions/view?id=first" },
  { name: "requests", path: "/search" },
  { name: "requests-open", path: "/search", act: "open-row" },
  { name: "requests-bad-filter", path: "/search?q=cost+%3E+%3E" },
  { name: "models", path: "/models" },
  { name: "model", path: "/models/view?name=claude-opus-5-5" },
  { name: "model-locked", path: "/models/view?name=claude-fable-5-2", cookies: { mock_role: "user" } },
  { name: "model-auto", path: "/models/view?name=auto" },
  { name: "connect", path: "/connect" },
  { name: "tools", path: "/tools", prepare: connectGitHub },
  { name: "tools-empty", path: "/tools", cookies: { mock_empty: "1" } },
  { name: "tools-failed", path: "/tools", cookies: { mock_fail: "/api/v1/mcp" } },
  {
    name: "tools-disconnect",
    path: "/tools",
    prepare: async (page) => {
      await connectGitHub(page);
      await gitHub(page).getByRole("button", { name: "Disconnect" }).click();
    },
  },
  {
    name: "tools-disconnected",
    path: "/tools",
    prepare: async (page) => {
      await connectGitHub(page);
      await gitHub(page).getByRole("button", { name: "Disconnect" }).click();
      await page.getByRole("button", { name: "Disconnect GitHub" }).click();
      await page.getByRole("status").filter({ hasText: "is disconnected" }).waitFor();
    },
  },
  { name: "tool-connect", path: "/tools/connect?server=linear" },
  { name: "tool-connect-already", path: "/tools/connect?server=github" },
  { name: "tool-connect-unknown", path: "/tools/connect?server=payroll" },
  { name: "tool-connected", path: "/tools/connected?result=connected&server=linear" },
  { name: "tool-canceled", path: "/tools/connected?result=canceled&server=linear" },
  { name: "tool-expired", path: "/tools/connected?result=expired" },
  { name: "tool-other-user", path: "/tools/connected?result=other-user&server=linear" },
  {
    name: "tool-refused",
    path: "/tools/connected?result=refused&server=linear&detail=invalid_scope%3A+the+scope+write+is+not+allowed",
  },
  { name: "admin-usage", path: "/admin/usage" },
  { name: "flow", path: "/admin/usage", clip: flowSection },
  {
    name: "flow-thin-band",
    path: "/admin/usage",
    clip: flowSection,
    // The thinnest band is the last one in the chart, because thin ones lie on top.
    prepare: async (page) => {
      const band = page.locator(`${flow} > a[aria-label*=' to ']`).last();
      await band.scrollIntoViewIfNeeded();
      const box = await band.boundingBox();
      if (box) await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    },
  },
  {
    name: "flow-keyboard",
    path: "/admin/usage",
    clip: flowSection,
    prepare: async (page) => {
      await page.locator(`${flow} [tabindex='0']`).focus();
      for (const key of ["ArrowDown", "ArrowRight", "ArrowDown"]) await page.keyboard.press(key);
    },
  },
  { name: "flow-sqrt", path: "/admin/usage?bands=sqrt", clip: flowSection },
  { name: "flow-log", path: "/admin/usage?bands=log", clip: flowSection },
  {
    name: "flow-opened",
    path: "/admin/usage",
    clip: flowSection,
    prepare: async (page) => {
      await page.locator(`${flow} [role='button'][aria-label^='model']`).click();
      await page.mouse.move(0, 0);
    },
  },
  {
    name: "flow-table",
    path: "/admin/usage",
    clip: flowSection,
    prepare: async (page) => {
      await page.locator(flowSection).getByRole("button", { name: "Show as a table" }).click();
    },
  },
  { name: "rings", path: "/admin/usage", clip: ringsSection },
  {
    name: "rings-pointed",
    path: "/admin/usage",
    clip: ringsSection,
    prepare: async (page) => {
      await page.locator(`${rings} [aria-level='2']`).first().hover();
    },
  },
  {
    name: "rings-opened",
    path: "/admin/usage",
    clip: ringsSection,
    prepare: async (page) => {
      await page.locator(`${rings} [aria-level='1']`).first().click();
      await page.mouse.move(0, 0);
    },
  },
  {
    name: "rings-models",
    path: "/admin/usage?rings=models",
    clip: ringsSection,
    prepare: async (page) => {
      await page.locator(`${rings} [tabindex='0']`).first().focus();
      for (const key of ["ArrowRight", "ArrowDown"]) await page.keyboard.press(key);
    },
  },
  { name: "admin-users", path: "/admin/users" },
  { name: "admin-user", path: "/admin/users/view?id=first" },
  { name: "admin-grants", path: "/admin/grants" },
  { name: "admin-upstreams", path: "/admin/upstreams" },
  { name: "health", path: "/admin/upstreams", clip: section("What failed, and on whose side") },
  {
    name: "health-outage",
    path: "/admin/upstreams",
    clip: section("What failed, and on whose side"),
    // Presses the column in which the first provider failed most.
    prepare: async (page) => {
      const strip = page.locator("[role='slider'] svg.overflow-visible").nth(1);
      await strip.scrollIntoViewIfNeeded();
      const box = await strip.boundingBox();
      const bars = await strip
        .locator("rect[fill^='url']")
        .evaluateAll((list) =>
          list.map((bar) => ({ x: bar.getBoundingClientRect().x, tall: bar.getBoundingClientRect().height })),
        );
      const worst = bars.sort((left, right) => right.tall - left.tall)[0];
      if (box && worst) await page.mouse.click(worst.x + 2, box.y + 10);
      await page.mouse.move(0, 0);
    },
  },
  { name: "health-hour", path: "/admin/upstreams?time=1" },
  { name: "health-week", path: "/admin/upstreams?time=168" },
  { name: "health-failed", path: "/admin/upstreams", cookies: { mock_fail: "/api/v1/health" } },
  // What the page shows with a gateway that has no health report yet.
  { name: "health-absent", path: "/admin/upstreams", cookies: { mock_without: "/api/v1/health" } },
  { name: "upstreams-test-provider", path: "/admin/upstreams", cookies: { mock_fake: "1" } },
  { name: "admin-config", path: "/admin/config" },
  { name: "admin-shadow", path: "/admin/shadow" },
  { name: "admin-audit", path: "/admin/audit" },
  { name: "admin-refused", path: "/admin/usage", cookies: { mock_role: "user" } },
  { name: "as-user", path: "/", cookies: { mock_role: "user" } },
  { name: "signed-out", path: "/signed-out" },
  { name: "not-found", path: "/nothing-here" },
  { name: "palette", path: "/", act: "palette" },
  { name: "help", path: "/search", act: "help" },
  { name: "account", path: "/", act: "account" },
  { name: "menu", path: "/", act: "menu" },
  { name: "focus", path: "/models", act: "focus" },
  // The opened request: why it went where it went, and what it carried.
  {
    name: "request-plain",
    path: `/search?q=${encodeURIComponent("status == 200 && attempts == 1")}`,
    prepare: openRow,
    clip: opened,
  },
  {
    name: "request-moved",
    path: `/search?q=${encodeURIComponent("attempts > 1 && status == 200")}`,
    prepare: openRow,
    clip: opened,
  },
  {
    name: "request-failed",
    path: `/search?q=${encodeURIComponent("attempts > 1 && error")}`,
    prepare: openRow,
    clip: opened,
  },
  {
    name: "request-content",
    path: `/search?q=${encodeURIComponent('status == 200 && client == "claude-code" && model == "gpt-6.2-sol"')}`,
    prepare: async (page) => {
      await openRow(page);
      await page.getByRole("button", { name: "Show what was sent and what came back" }).click();
      await page.getByRole("tab", { name: "What was sent" }).waitFor();
    },
    clip: opened,
  },
  {
    name: "request-content-raw",
    path: `/search?q=${encodeURIComponent('status == 200 && client == "codex"')}`,
    prepare: async (page) => {
      await openRow(page);
      await page.getByRole("button", { name: "Show what was sent and what came back" }).click();
      await page.getByRole("tab", { name: "What came back" }).click();
      await page.getByRole("tabpanel", { name: "What came back" }).getByRole("button", { name: "Raw JSON" }).click();
    },
    clip: opened,
  },
  {
    name: "request-restricted",
    path: "/search?scope=all",
    cookies: { mock_role: "viewer" },
    prepare: openRow,
    clip: opened,
  },
  { name: "request-no-content", path: "/search", cookies: { mock_content: "off" }, prepare: openRow, clip: opened },
  // A body whose long texts were cut is still a conversation.
  {
    name: "request-content-cut",
    path: "/search",
    cookies: { mock_content: "cut" },
    prepare: async (page) => {
      await openRow(page);
      await page.getByRole("button", { name: "Show what was sent and what came back" }).click();
      await page.getByRole("tab", { name: "What was sent" }).waitFor();
    },
    clip: opened,
  },
  // One that ends in the middle can only be shown as text.
  {
    name: "request-content-broken",
    path: "/search",
    cookies: { mock_content: "broken" },
    prepare: async (page) => {
      await openRow(page);
      await page.getByRole("button", { name: "Show what was sent and what came back" }).click();
      await page.getByRole("tab", { name: "What was sent" }).waitFor();
    },
    clip: opened,
  },
  {
    name: "request-headers",
    path: `/search?q=${encodeURIComponent('status == 200 && client == "claude-code" && model == "gpt-6.2-sol"')}`,
    prepare: async (page) => {
      await openRow(page);
      await page.getByRole("button", { name: "Show what was sent and what came back" }).click();
      await page.getByText(/headers\. The gateway kept none/).click();
    },
    clip: opened,
  },
  // Each reason a gateway that keeps content has nothing of a request, and the rule that forbids keeping.
  {
    name: "request-kept-nowhere",
    path: `/search?q=${encodeURIComponent('status == 200 && model == "claude-fable-5-2"')}&scope=all`,
    prepare: openRow,
    clip: opened,
  },
  { name: "request-expired", path: "/search", cookies: { mock_content: "expired" }, prepare: openRow, clip: opened },
  { name: "request-pending", path: "/search", cookies: { mock_content: "pending" }, prepare: openRow, clip: opened },
  { name: "request-lost", path: "/search", cookies: { mock_content: "lost" }, prepare: openRow, clip: opened },
  { name: "refusals-none", path: "/search?show=refused", cookies: { mock_empty: "1" } },
  { name: "content-notice", path: "/", clip: "[role=note]" },
  // The whole page with a request open, to see that nothing sticks out of a phone.
  {
    name: "request-open-page",
    path: `/search?q=${encodeURIComponent("attempts > 1 && error")}&open=first`,
    prepare: async (page) => {
      await page.getByText("Why it went here").waitFor();
      const wide = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      );
      if (wide > 0) console.error(`request-open-page: the page is ${wide}px wider than the screen`);
    },
  },
  // What the link "Open one" of a failover on the Providers page leads to.
  { name: "request-from-failover", path: `/search?q=${encodeURIComponent("attempts > 1")}&scope=all&open=first` },
  {
    name: "session-id-narrow",
    path: "/sessions/view?id=first",
    prepare: (page) => page.setViewportSize({ width: 1000, height: 800 }),
    clip: "main :has(> h1)",
  },
  // Someone the identity provider sent who never sent a request: no budgets, no block, no spending.
  {
    name: "user-not-seen",
    path: `/admin/users/view?id=${encodeURIComponent("scim:00000000-0000-4000-b000-000000000001")}`,
  },
  // A person the identity provider turned off, who sent requests before that.
  { name: "user-deactivated", path: "/admin/users/view?id=deactivated" },
  { name: "groups", path: "/admin/groups" },
  { name: "groups-empty", path: "/admin/groups", cookies: { mock_empty: "1" } },
  { name: "group", path: "/admin/groups/view?id=engineering" },
  { name: "group-token", path: `/admin/groups/view?id=${encodeURIComponent("token:admin")}` },
  { name: "group-nobody", path: "/admin/groups/view?id=platform" },
  // Where "budgets.weekly" on a group leads.
  { name: "config-at", path: `/admin/config?at=${encodeURIComponent("budgets.weekly")}` },
  { name: "account-deactivated", path: "/", cookies: { mock_account: "deactivated" } },
  { name: "account-not-provisioned", path: "/sessions", cookies: { mock_account: "not_provisioned" } },
  { name: "refusals", path: "/search?show=refused&scope=all" },
  {
    name: "refusals-open",
    path: "/search?show=refused&scope=all",
    prepare: async (page) => {
      await page.getByRole("button", { expanded: false }).nth(1).click();
      await page.waitForTimeout(300);
    },
  },
  { name: "refusals-mine", path: "/search?show=refused", cookies: { mock_role: "user" } },
  // A request the gateway refused before it started, found by the ID the program got back.
  {
    name: "request-refused",
    path: `/search?q=${encodeURIComponent('request == "019b76da-a800-79dd-84e4-61268c8034f5"')}&scope=all`,
  },
  {
    name: "request-refused-nowhere",
    path: `/search?q=${encodeURIComponent('request == "019b76da-b1c4-7a02-9c11-3fd27e5a9b60"')}&scope=all`,
  },
  // A Codex conversation with named subagents, one of them started by another.
  { name: "session-codex", path: `/sessions/view?id=${codexSession}` },
  // The same requests as the gateway stored them before it knew Codex subagents.
  { name: "session-codex-no-agents", path: `/sessions/view?id=${codexSessionWithoutAgents}` },
];

const sizes = [
  { name: "desktop", width: 1440, height: 900 },
  { name: "phone", width: 390, height: 844 },
];

/** Details are addressed by an ID that the mock invents, so ask it for one. */
async function firstId(context: BrowserContext, path: string): Promise<string> {
  const answer = await context.request.get(base + path);
  const { items } = (await answer.json()) as { items: { id: string }[] };
  return encodeURIComponent(items[0]?.id ?? "");
}

const browser = await chromium.launch();
mkdirSync(directory, { recursive: true });

for (const size of sizes) {
  for (const theme of ["light", "dark"] as const) {
    for (const shot of shots) {
      const name = `${shot.name}-${size.name}-${theme}`;
      if (only && !name.includes(only)) continue;
      const context = await browser.newContext({
        viewport: { width: size.width, height: size.height },
        deviceScaleFactor: size.name === "phone" ? 2 : 1,
        colorScheme: theme,
        reducedMotion: "reduce",
      });
      await context.addCookies(
        Object.entries(shot.cookies ?? {}).map(([key, value]) => ({ name: key, value, url: base })),
      );
      let path = shot.path;
      if (path.includes("id=deactivated")) {
        const answer = await context.request.get(`${base}/api/v1/users?limit=500`);
        const { items } = (await answer.json()) as { items: { id: string; active: boolean }[] };
        path = path.replace("deactivated", encodeURIComponent(items.find(({ active }) => !active)?.id ?? ""));
      }
      if (path.includes("id=first")) {
        const list = path.startsWith("/sessions") ? "/api/v1/sessions" : "/api/v1/users";
        path = path.replace("first", await firstId(context, list));
      }
      const page = await context.newPage();
      const problems: string[] = [];
      page.on("pageerror", (error) => problems.push(error.message));
      await page.goto(`${base}/ui${path}`, { waitUntil: "networkidle" });
      await page.waitForTimeout(400);
      if (shot.act === "palette") await page.keyboard.press("Control+k");
      if (shot.act === "help") await page.keyboard.press("?");
      if (shot.act === "open-row") await page.locator("[data-row-target]").first().click();
      if (shot.act === "account") await page.getByRole("button", { name: /^Account of/ }).click();
      if (shot.act === "menu") {
        // Only narrow screens have the menu.
        const menu = page.getByRole("button", { name: "Menu" });
        if (await menu.isVisible()) await menu.click();
      }
      if (shot.act === "focus") for (let press = 0; press < 4; press++) await page.keyboard.press("Tab");
      if (shot.prepare) await shot.prepare(page);
      if (shot.act || shot.prepare) await page.waitForTimeout(300);
      if (shot.clip)
        await page
          .locator(shot.clip)
          .first()
          .screenshot({ path: join(directory, `${name}.png`) });
      else await page.screenshot({ path: join(directory, `${name}.png`), fullPage: !shot.act });
      for (const problem of problems) console.error(`${name}: ${problem}`);
      await context.close();
    }
  }
}

await browser.close();
