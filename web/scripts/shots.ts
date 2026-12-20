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
