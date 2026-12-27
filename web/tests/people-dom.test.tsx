// @vitest-environment happy-dom
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { MeProvider } from "@/components/session-context";
import { Shell } from "@/components/shell";
import { request } from "@/lib/api/client";
import type { User } from "@/lib/api/types.gen";
import { lineOfPlace } from "@/lib/config-place";
import { groupHref, provisioningGuide } from "@/lib/navigation";
import { GroupView } from "@/views/group";
import { GroupsView } from "@/views/groups";
import { UserView } from "@/views/user";
import { groupsOf } from "@/views/users";
import { createMock } from "../mock/api";
import { configYAML, generateData, me } from "../mock/data";

const now = Date.parse("2026-12-20T12:00:00Z");
const data = generateData(now);

test("the mock has people the identity provider sent, with and without requests, and one it turned off", () => {
  const sent = data.users.filter(({ source }) => source === "scim");
  expect(sent.length).toBe(2);
  for (const user of sent) {
    expect(user.id.startsWith("scim:")).toBe(true);
    expect(user.firstSeen).toBeUndefined();
    expect(user.lastSeen).toBeUndefined();
    expect(data.events.some((event) => event.user === user.id)).toBe(false);
  }
  expect(data.users.filter(({ active }) => !active).map(({ source }) => source)).toEqual(["both"]);
  expect(data.users.some(({ source, lastSync }) => source === "signIn" && lastSync === undefined)).toBe(true);
});

test("a group in the token and from the identity provider is named once", () => {
  const user = {
    ...data.users[0],
    provisionedGroups: [
      { id: "1", name: "engineering" },
      { id: "2", name: "platform" },
    ],
    groups: ["admin", "engineering"],
  };
  expect(groupsOf(user)).toEqual(["engineering", "platform", "admin"]);
});

vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(window.location.search),
  usePathname: () => window.location.pathname,
  useRouter: () => ({ replace: () => {}, push: () => {} }),
}));

const asked: string[] = [];
let cookies: Record<string, string> = {};

beforeEach(() => {
  asked.length = 0;
  cookies = {};
  const mock = createMock(() => now);
  vi.stubGlobal("fetch", async (path: string) => {
    asked.push(path);
    const answer = mock({ method: "GET", url: new URL(path, "http://gateway.test"), cookies, csrf: false, body: {} });
    return new Response(JSON.stringify(answer.body ?? {}), { status: answer.status });
  });
});
afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
});

function openPerson(id: string) {
  window.history.replaceState(null, "", `/admin/users/view?id=${encodeURIComponent(id)}`);
  render(
    <MeProvider>
      <UserView />
    </MeProvider>,
  );
}

test("someone who signs in and is sent by the identity provider has budgets, a block and links to their groups", async () => {
  const user = data.users.find(({ id, source, active }) => id !== me && source === "both" && active) as User;
  openPerson(user.id);
  expect(await screen.findByRole("button", { name: "Block" })).toBeTruthy();
  expect(await screen.findByRole("heading", { name: "Budgets" })).toBeTruthy();
  expect(screen.getByText("The identity provider, and their own requests.")).toBeTruthy();
  const group = screen.getAllByRole("link", { name: user.provisionedGroups[0].name })[0];
  expect(group.getAttribute("href")).toBe(groupHref(user.provisionedGroups[0].id));
  expect(screen.queryByText(/Deactivated:/)).toBeNull();
});

test("someone the identity provider sent who never sent a request has no budgets, block or spending, and none is asked for", async () => {
  const user = data.users.find(({ source }) => source === "scim") as User;
  openPerson(user.id);
  expect(await screen.findByText("The identity provider, which sent them.")).toBeTruthy();
  expect(screen.getAllByText("No request yet")).toHaveLength(2);
  expect(screen.queryByRole("button", { name: "Block" })).toBeNull();
  expect(screen.queryByRole("heading", { name: "Budgets" })).toBeNull();
  expect(screen.queryByRole("link", { name: "Their requests" })).toBeNull();
  expect(screen.queryByText("Cut off early")).toBeNull();
  expect(asked.filter((path) => /budgets|grants|usage/.test(path))).toEqual([]);
});

test("a deactivated account says so and where to change it, and keeps what the person spent", async () => {
  const user = data.users.find(({ active }) => !active) as User;
  openPerson(user.id);
  expect(await screen.findByText("Deactivated: the gateway refuses every request of this person")).toBeTruthy();
  expect(screen.getByText(/Activate it there/)).toBeTruthy();
  expect(await screen.findByRole("heading", { name: "Budgets" })).toBeTruthy();
});

test("the list of groups says where each comes from and links each place in the configuration", async () => {
  render(<GroupsView />);
  const row = (await screen.findByRole("link", { name: "engineering" })).closest("tr") as HTMLElement;
  expect(within(row).getByText("Identity provider")).toBeTruthy();
  // A rule of a policy is no line of the configuration, so it is text.
  expect(within(row).getByText("budget budget/main.sigil:10").closest("a")).toBeNull();
  const admin = screen.getByRole("link", { name: "admin" }).closest("tr") as HTMLElement;
  expect(within(admin).getByText("Sign-in tokens")).toBeTruthy();
  expect(within(admin).getByRole("link", { name: "auth.adminGroups" }).getAttribute("href")).toBe(
    "/admin/config?at=auth.adminGroups",
  );
  expect(screen.getByRole("link", { name: "admin" }).getAttribute("href")).toBe("/admin/groups/view?id=token%3Aadmin");
  // design, sales and the role of the build pipeline.
  expect(screen.getByText(/No rule names 3 of them/)).toBeTruthy();
});

test("without groups the page says how they get there and links the guide", async () => {
  cookies = { mock_empty: "1" };
  render(<GroupsView />);
  expect(await screen.findByText("The gateway knows no group yet")).toBeTruthy();
  expect(screen.getByRole("link", { name: "The provisioning guide" }).getAttribute("href")).toBe(provisioningGuide);
});

test("a group names its people, the ones turned off, and is found by its name", async () => {
  window.history.replaceState(null, "", "/admin/groups/view?id=engineering");
  render(<GroupView />);
  expect(await screen.findByRole("heading", { name: "engineering" })).toBeTruthy();
  expect(await screen.findByText(/1 account is turned off/)).toBeTruthy();
  expect(screen.getByRole("link", { name: "Ines Newcomer" }).getAttribute("href")).toMatch(/id=scim%3A/);
});

test.each([
  ["deactivated", "Your account is turned off", "Your account is deactivated at the identity provider."],
  [
    "not_provisioned",
    "Your account isn't set up for the gateway",
    "The identity provider hasn't sent your account to the gateway.",
  ],
])(
  "an account that is %s gets a page with the gateway's words, no sign-in and no second try",
  async (kind, title, message) => {
    cookies = { mock_account: kind };
    render(<Shell>inside</Shell>);
    expect(await screen.findByRole("heading", { name: title })).toBeTruthy();
    expect(screen.getByText(message)).toBeTruthy();
    expect(screen.queryByText("inside")).toBeNull();
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
    expect(window.location.pathname).toBe("/");
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(asked.filter((path) => path.includes("/api/v1/me"))).toHaveLength(1);
  },
);

test("an account turned off while a page is open replaces the page, whichever request hears of it", async () => {
  render(
    <Shell>
      <GroupsView />
    </Shell>,
  );
  expect(await screen.findByRole("link", { name: "engineering" })).toBeTruthy();
  cookies = { mock_account: "deactivated" };
  await expect(request("/api/v1/groups")).rejects.toMatchObject({ code: "account_deactivated" });
  expect(await screen.findByRole("heading", { name: "Your account is turned off" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "engineering" })).toBeNull();
});

test("a place in the configuration is found by key and by the name of a list entry", () => {
  const line = (place: string) => configYAML.split("\n")[lineOfPlace(configYAML, place) ?? -1];
  expect(line("auth.adminGroups")).toBe("  adminGroups: [admin]");
  expect(line("budgets.weekly")).toBe("  - name: weekly");
  expect(line("upstreams.bedrock")).toBe("  bedrock:");
  expect(line("restrictedModelGroups")).toBe("restrictedModelGroups: [fable]");
  // A part that isn't there leaves the last one that is.
  expect(line("budgets.monthly")).toBe("budgets:");
  expect(lineOfPlace(configYAML, "scim.issuer")).toBeUndefined();
});
