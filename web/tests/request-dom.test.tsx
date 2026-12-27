// @vitest-environment happy-dom
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { Bodies, Carried } from "@/components/content";
import { RefusedById, Story } from "@/components/decision";
import { RequestTable } from "@/components/request-table";
import { MeProvider } from "@/components/session-context";
import { Id } from "@/components/values";
import type {
  AuditList,
  Decision,
  Me,
  RefusedRequestList,
  StoredContent,
  UsageEvent,
  UsageEventList,
} from "@/lib/api/types.gen";
import { bytes, readable, startOf } from "@/lib/content";
import { decisionText, isPlain, requestIdIn } from "@/lib/decision";
import { rangeOf } from "@/lib/url-state";
import { Refusals } from "@/views/refusals";
import { createMock, type MockRequest } from "../mock/api";

const now = Date.parse("2026-12-17T12:00:00Z");
const mock = createMock(() => now);
let cookies: Record<string, string> = {};
let asked: string[] = [];

function get<T>(path: string, method = "GET"): T {
  const request: MockRequest = { method, url: new URL(path, "http://gateway.test"), cookies, csrf: true, body: {} };
  const answer = mock(request);
  if (answer.status >= 400) throw new Error(`${answer.status} ${path}`);
  return answer.body as T;
}

beforeEach(() => {
  cookies = {};
  asked = [];
  vi.stubGlobal("fetch", async (path: string) => {
    asked.push(path);
    const answer = mock({ method: "GET", url: new URL(path, "http://gateway.test"), cookies, csrf: false, body: {} });
    return new Response(JSON.stringify(answer.body ?? {}), { status: answer.status });
  });
});
afterEach(cleanup);

const events = (q: string) =>
  // Without the requests of the last two minutes, which the mock gateway hasn't stored yet.
  get<UsageEventList>(`/api/v1/usage/events?limit=1000&order=desc&q=${encodeURIComponent(q)}`).items.filter(
    ({ contentNotKept }) => contentNotKept !== "pending",
  );
const decisionOf = (id: string) => get<Decision>(`/api/v1/usage/events/${id}/decision`);

test("a request that went the usual way gets one line, and one that didn't gets its steps", () => {
  const all = events("status == 200");
  const plain = all.map(({ requestId }) => decisionOf(requestId)).find(isPlain) as Decision;
  render(<Story decision={plain} />);
  expect(screen.getByText(/which answered on the first try/).textContent).toMatch(
    /^It went to \S+, the first provider of \S+, which answered on the first try after .+\. The gateway changed nothing about it\.$/,
  );
  // The steps are there for whoever wants them, folded.
  expect(screen.getByText("Every step").closest("details")?.open).toBe(false);
  cleanup();

  const moved = events("attempts > 1 && status == 200").map(({ requestId }) => decisionOf(requestId))[0];
  expect(isPlain(moved)).toBe(false);
  render(<Story decision={moved} />);
  expect(screen.queryByText("Every step")).toBeNull();
  const calls = screen.getByText("The calls").parentElement as HTMLElement;
  expect(within(calls).getAllByRole("listitem")).toHaveLength(moved.attempts.length);
  const first = moved.attempts[0];
  expect(calls.textContent).toContain(first.next?.sentence);
  // The code stands in small print after its sentence, and one button copies the whole decision.
  expect(calls.textContent).toContain(`${first.next?.sentence} ${first.next?.code}`);
  expect(screen.queryByRole("button", { name: /^Copy the code/ })).toBeNull();
  expect(screen.getAllByRole("button", { name: "Copy as text" })).toHaveLength(1);
  expect(decisionText(moved)).toContain(`[${first.next?.code}]`);
});

test("the rule that routed a request follows the one that allowed it, and is left out when there is none", () => {
  const routed = events("status == 200")
    .map(({ requestId }) => decisionOf(requestId))
    .find((decision) => decision.allowed && decision.routed) as Decision;
  render(<Story decision={routed} />);
  const allowed = screen.getByText("Allowed").parentElement as HTMLElement;
  const step = screen.getByText("Routed").parentElement as HTMLElement;
  expect(step.textContent).toContain(routed.routed?.sentence);
  expect(step.textContent).toContain("route_rule");
  expect(step.className).toBe(allowed.className);
  expect(allowed.nextElementSibling).toBe(step);
  expect(decisionText(routed)).toContain(`Routed: ${routed.routed?.sentence} [route_rule]`);
  cleanup();

  render(<Story decision={{ ...routed, routed: undefined }} />);
  expect(screen.getByText("Allowed")).toBeTruthy();
  expect(screen.queryByText("Routed")).toBeNull();
  expect(decisionText({ ...routed, routed: undefined })).not.toContain("Routed: ");
  cleanup();
});

test("skipped providers, a renamed model and changes are each told with their reason", () => {
  const decisions = events("status == 200").map(({ requestId }) => decisionOf(requestId));
  const skipped = decisions.find(({ candidates }) => candidates[0].outcome === "skipped") as Decision;
  expect(isPlain(skipped)).toBe(false);
  render(<Story decision={skipped} />);
  const providers = screen.getByText("Providers").parentElement as HTMLElement;
  const lines = within(providers).getAllByRole("listitem");
  expect(lines[0].textContent).toContain(
    `${skipped.candidates[0].upstream} Skipped. ${skipped.candidates[0].reason?.sentence}`,
  );
  expect(lines[1].textContent).toContain("Called. It is the first upstream in order that isn't out.");
  cleanup();

  const renamed = decisions.find((decision) => decision.renamed) as Decision;
  render(<Story decision={renamed} />);
  expect(screen.getByText("Asked for").parentElement?.textContent).toContain(renamed.renamed?.sentence);
  cleanup();

  const changed = decisions.find(({ changes }) => changes?.some(({ code }) => code === "translated"));
  render(<Story decision={changed as Decision} />);
  expect(screen.getByText("Changed").parentElement?.textContent).toMatch(
    /The request was translated from "\w+" to "\w+"/,
  );
  cleanup();

  const plain = decisions.find(isPlain) as Decision;
  expect(decisionText(plain)).not.toContain("Changed: ");
  expect(decisionText(plain).split("\n")[0]).toBe(`Asked for ${plain.requestedModel}, ran as ${plain.model}.`);
});

test("stored content is fetched only when asked for, and the reading is written down", async () => {
  const user = userEvent.setup();
  const [event] = events('status == 200 && client == "claude-code"');
  expect(event.content).toBe("readable");
  render(<RequestTable events={[event]} now={now} />);
  await user.click(screen.getByRole("button", { name: /Details/ }));
  await screen.findByText("Why it went here");
  expect(asked.some((path) => path.endsWith("/decision"))).toBe(true);
  expect(asked.some((path) => path.endsWith("/content"))).toBe(false);
  expect(screen.getByText("Opening it is written into the audit log.")).toBeTruthy();

  await user.click(screen.getByRole("button", { name: "Show what was sent and what came back" }));
  await screen.findByRole("tab", { name: "What was sent" });
  expect(asked.filter((path) => path.endsWith("/content"))).toHaveLength(1);
  const [entry] = get<AuditList>("/api/v1/audit").items;
  expect(entry).toMatchObject({ action: "content.read", details: { request: event.requestId } });
});

test("content that is kept from the viewer is one line, and none is nothing", async () => {
  const user = userEvent.setup();
  cookies = { mock_role: "viewer" };
  const other = events("status == 200").find(({ content }) => content === "restricted") as UsageEvent;
  render(<RequestTable events={[other]} now={now} />);
  await user.click(screen.getByRole("button", { name: /Details/ }));
  expect(
    screen.getByText(/but you may not read it\. Only admins it names as\s+readers can, also for your own requests\./),
  ).toBeTruthy();
  expect(screen.queryByRole("button", { name: /Show what was sent/ })).toBeNull();
  expect(() => get(`/api/v1/usage/events/${other.requestId}/content`)).toThrow("403");
  expect(get<Me>("/api/v1/me").contentStorage).toEqual({ retentionHours: 72, readers: 4 });
  cleanup();

  cookies = { mock_content: "off" };
  const [bare] = events("status == 200");
  expect(bare.content).toBeUndefined();
  expect(get<Me>("/api/v1/me").contentStorage).toBeUndefined();
  render(<RequestTable events={[bare]} now={now} />);
  await user.click(screen.getByRole("button", { name: /Details/ }));
  await screen.findByText("Why it went here");
  expect(screen.queryByText("What it carried")).toBeNull();
  expect(asked.some((path) => path.endsWith("/content"))).toBe(false);
});

test("a body reads as a conversation in all three formats, with the raw JSON a press away", async () => {
  const user = userEvent.setup();
  const all = events("status == 200");
  const contentOf = (id: string) => get<StoredContent>(`/api/v1/usage/events/${id}/content`);
  const whole = (event: UsageEvent) => contentOf(event.requestId);

  for (const client of ["claude-code", "codex"]) {
    const content = all
      .filter((event) => event.client === client)
      .map(whole)
      .find(({ sent }) => !sent.truncated) as StoredContent;
    const sent = readable(content.sent);
    expect(sent?.turns.map(({ role }) => role)).toEqual(["system", "user", "assistant", "tool"]);
    expect(sent?.turns[2].parts.at(-1)).toMatchObject({ kind: "tool_call", name: "read_file" });
    expect(sent?.turns[3].parts[0].kind).toBe("tool_result");
    expect(sent?.tools).toContain("read_file");
    const answer = readable(content.answer as StoredContent["answer"] & object);
    expect(answer?.turns.flatMap(({ parts }) => parts.map(({ kind }) => kind))).toEqual(["text", "tool_call"]);
  }
  // The Chat format keeps tool calls beside the message and results in a role of their own.
  const chat = readable({
    format: "chat",
    body: JSON.stringify({
      messages: [
        { role: "user", content: "hi" },
        { role: "assistant", content: null, tool_calls: [{ function: { name: "look", arguments: '{"a":1}' } }] },
        { role: "tool", content: "found" },
      ],
    }),
  });
  expect(chat?.turns.map(({ role, parts }) => [role, parts[0].kind])).toEqual([
    ["user", "text"],
    ["assistant", "tool_call"],
    ["tool", "tool_result"],
  ]);
  expect(chat?.turns[1].parts[0].text).toBe('{\n  "a": 1\n}');

  const content = all.map(whole).find(({ sent, forwarded }) => !sent.truncated && forwarded) as StoredContent;
  render(<Bodies content={content} />);
  expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual([
    "What was sent",
    "As the provider got it",
    "What came back",
  ]);
  expect(screen.getByText(/^Called read_file with$/)).toBeTruthy();
  // The file the tool returned is long, so it is folded.
  const more = screen.getByRole("button", { name: /^Show all [\d,]+ characters$/ });
  expect(screen.queryByText(/step39/)).toBeNull();
  await user.click(more);
  expect(screen.getByText(/step39/)).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Raw JSON" }));
  expect(screen.getByText(/"max_/).tagName).toBe("PRE");
  expect(screen.getByRole("button", { name: "Copy the JSON" })).toBeTruthy();
});

test("a body that was cut off says so, as a conversation while it is JSON and as text when it isn't", () => {
  const [event] = events("status == 200");
  cookies = { mock_content: "cut" };
  const cut = get<StoredContent>(`/api/v1/usage/events/${event.requestId}/content`);
  expect(cut.sent.truncated).toBe(true);
  expect(readable(cut.sent)).toBeDefined();
  expect(cut.sent.body).toContain("[CUT]");
  render(<Bodies content={cut} />);
  expect(screen.getByText("Only a part was kept.").parentElement?.textContent).toMatch(
    /^Only a part was kept\. The gateway stores [\d.]+ k?B of the 1\.5 MB this body had, so its long texts end early, each where it says \[CUT\]\.$/,
  );
  expect(screen.getAllByRole("button", { name: "Raw JSON" }).length).toBeGreaterThan(0);
  cleanup();

  cookies = { mock_content: "broken" };
  const broken = get<StoredContent>(`/api/v1/usage/events/${event.requestId}/content`);
  expect(readable(broken.sent)).toBeUndefined();
  render(<Bodies content={{ sent: broken.sent }} />);
  expect(screen.getByText("Only the start was kept.").parentElement?.textContent).toMatch(
    /so it ends in the middle and can only be shown as text\.$/,
  );
  expect(screen.queryByRole("button", { name: "Raw JSON" })).toBeNull();
  expect(bytes(512)).toBe("512 B");
  expect(bytes(3_400)).toBe("3.4 kB");
  expect(startOf("word ".repeat(200)).length).toBeLessThanOrEqual(600);
});

test("an ID stays whole for copying and on one line for reading", () => {
  const value = "35b4c38d-642a-4a9e-a1d4-da037ebfd7e4";
  render(<Id value={value} what="the session ID" />);
  const shown = screen.getByTitle(value);
  expect(shown.textContent).toBe(value);
  expect(shown.className).toContain("whitespace-nowrap");
  // The middle gives way, the end never does.
  expect([...shown.children].map((part) => part.textContent)).toEqual([value.slice(0, -6), value.slice(-6)]);
  expect(shown.children[0].className).toContain("truncate");
  expect(screen.getByRole("button", { name: "Copy the session ID" })).toBeTruthy();
});

test("a request from before the gateway kept its candidates is told by its calls", () => {
  const old: Decision = {
    requestedModel: "gpt-6.2-sol",
    model: "gpt-6.2-sol",
    candidates: [],
    attempts: [
      {
        upstream: "bedrock",
        modelId: "gpt-6.2-sol",
        endpoint: "mantle",
        status: 200,
        firstByteMillis: 900,
        durationMillis: 4_000,
      },
    ],
  };
  expect(isPlain(old)).toBe(true);
  render(<Story decision={old} />);
  expect(screen.getByText(/which answered on the first try/).textContent).toBe(
    "It went to bedrock, which answered on the first try after 900 ms. The gateway changed nothing about it.",
  );
  expect(screen.getByText("Providers").parentElement?.textContent).toContain("didn't keep which providers");
  expect(screen.getByText("The call").parentElement?.textContent).toContain("as gpt-6.2-sol on mantle");
});

test("a call without an answer says how it failed, and a failed last call says why nothing followed", () => {
  const failed: Decision = {
    requestedModel: "gpt-6.2-sol",
    model: "gpt-6.2-sol",
    candidates: [{ upstream: "bedrock", outcome: "called" }],
    attempts: [
      {
        upstream: "bedrock",
        status: 0,
        error: "timeout",
        durationMillis: 10_000,
        next: { code: "stopped_nowhere", sentence: "No other provider has the model." },
      },
    ],
  };
  expect(isPlain(failed)).toBe(false);
  render(<Story decision={failed} />);
  const call = screen.getByText("The call").parentElement as HTMLElement;
  expect(call.textContent).toContain("no answer in time");
  expect(call.textContent).not.toContain("status 0");
  expect(call.textContent).toContain("No other provider has the model. stopped_nowhere");
  expect(decisionText(failed)).toContain(
    "Try 1, bedrock: no answer in time after 10000 ms. Then: No other provider has the model. [stopped_nowhere]",
  );
});

test("the headers of what was sent are a fold below the body", () => {
  const [event] = events('status == 200 && client == "claude-code"');
  const content = { ...get<StoredContent>(`/api/v1/usage/events/${event.requestId}/content`) };
  content.sent = {
    ...content.sent,
    headers: { "User-Agent": ["claude-code/2.1.0"], "Content-Type": ["application/json"] },
  };
  render(<Bodies content={content} />);
  expect(screen.getByText(/^2 headers\. The gateway kept none that looks like a\s+credential$/)).toBeTruthy();
  expect(screen.getByText("User-Agent").nextElementSibling?.textContent).toBe("claude-code/2.1.0");
});

test("a request that only searched the web says that no provider was needed", () => {
  const changes = [{ code: "web_search_only", sentence: "Web searches the gateway ran for the client: 2." }];
  render(
    <Story decision={{ requestedModel: "gpt-6.2-sol", model: "gpt-6.2-sol", candidates: [], attempts: [], changes }} />,
  );
  expect(screen.getByText(/^Web searches the gateway ran for the client: 2\./)).toBeTruthy();
  expect(screen.queryByText(/kept no record/)).toBeNull();
});

test("a request the gateway kept no decision of says so, and doesn't claim that no provider was called", () => {
  render(<Story decision={{ requestedModel: "gpt-6.2-sol", model: "gpt-6.2-sol", candidates: [], attempts: [] }} />);
  expect(screen.getByText("The gateway kept no record of how it chose a provider for this request.")).toBeTruthy();
  expect(screen.queryByText("No provider was called.")).toBeNull();
  expect(screen.queryByRole("button", { name: "Copy as text" })).toBeNull();
});

test("a gateway that keeps content says why it has nothing of a request", async () => {
  // Under a rule of zero data retention nothing is stored, and the event says so.
  const unkept = events('status == 200 && model == "claude-fable-5-2"');
  expect(unkept.every(({ content, contentNotKept }) => content === undefined && contentNotKept === "policy")).toBe(
    true,
  );
  // Older than the gateway keeps content.
  const old = get<UsageEventList>("/api/v1/usage/events?limit=50&q=status%20%3D%3D%20200").items;
  expect(old.some(({ contentNotKept }) => contentNotKept === "expired")).toBe(true);
  expect(() => get(`/api/v1/usage/events/${unkept[0].requestId}/content`)).toThrow("404");

  const cases: [UsageEvent["contentNotKept"], RegExp][] = [
    ["policy", /^Nothing was kept\. A rule says that nobody may store/],
    ["expired", /^It is gone\. The gateway deletes what it kept after 3 days\.$/],
    ["pending", /^Not stored yet\./],
    [undefined, /can't say why/],
  ];
  for (const [contentNotKept, words] of cases) {
    render(
      <MeProvider>
        <Carried event={{ ...unkept[0], contentNotKept }} />
      </MeProvider>,
    );
    expect(await screen.findByText(words)).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Show what was sent/ })).toBeNull();
    cleanup();
  }
});

test("the owner of a request is told they can't read it back, like anyone who isn't a reader", () => {
  cookies = { mock_role: "user" };
  const mine = events("status == 200").filter(({ contentNotKept }) => !contentNotKept);
  expect(mine.length).toBeGreaterThan(0);
  expect(mine.every(({ content }) => content === "restricted")).toBe(true);
  expect(() => get(`/api/v1/usage/events/${mine[0].requestId}/content`)).toThrow("403");
});

test("the list of refused requests says how many the gateway only counted, and opens each one's reason", async () => {
  const user = userEvent.setup();
  const list = get<RefusedRequestList>("/api/v1/refusals");
  expect(list.notListed).toBe(35);
  // A user gets their own, and may not ask for somebody else's.
  cookies = { mock_role: "user" };
  const own = get<RefusedRequestList>("/api/v1/refusals").items;
  expect(own.length).toBe(3);
  expect(() => get(`/api/v1/refusals?user=${encodeURIComponent(list.items[1].user)}`)).toThrow("403");
  cookies = {};

  render(<Refusals everyone now={now} range={rangeOf("7", now)} />);
  expect(
    await screen.findByText(/the gateway refused 12 requests before they started\. 35 more came so fast/),
  ).toBeTruthy();
  const burst = screen.getByText(/and 31 more in the same minute that were only counted/);
  expect(burst.textContent).toContain("asked for gpt-6.2-sol, answered with status 429");
  expect(asked.filter((path) => path.includes("/decision"))).toEqual([]);
  await user.click(screen.getAllByRole("button", { expanded: false })[0]);
  expect(await screen.findByText("Why it went nowhere")).toBeTruthy();
  expect(asked.filter((path) => path.includes("/decision"))).toHaveLength(1);
});

test("without refusals the list says what would be refused", async () => {
  cookies = { mock_empty: "1" };
  render(
    <MeProvider>
      <Refusals everyone={false} now={now} range={rangeOf("1", now)} />
    </MeProvider>,
  );
  expect(await screen.findByText("The gateway refused none of your requests")).toBeTruthy();
});

test("a refused request leads with why, and says that nothing was called or billed", () => {
  const refused = get<Decision>("/api/v1/usage/events/019b76da-a800-79dd-84e4-61268c8034f5/decision");
  expect(isPlain(refused)).toBe(false);
  render(<Story decision={refused} />);
  const why = screen.getByText("Refused").parentElement as HTMLElement;
  expect(why.textContent).toContain('The gateway refused it. The budget "weekly" is used up');
  expect(why.textContent).toContain("refused_budget");
  expect(why.textContent).toContain("The program got status 429 with the error budget_exceeded.");
  expect(screen.getByText("The calls").parentElement?.textContent).toContain(
    "No provider was called, so nothing was billed.",
  );
  expect(screen.getByText("Why it went nowhere")).toBeTruthy();
  expect(screen.queryByText("Changed")).toBeNull();
  expect(decisionText(refused).split("\n")[1]).toMatch(
    /^Refused: The budget "weekly" is used up.* \[refused_budget\] Answered with status 429, budget_exceeded\.$/,
  );
  cleanup();

  // When no provider may serve, each one says why.
  const nowhere = get<Decision>("/api/v1/usage/events/019b76da-b1c4-7a02-9c11-3fd27e5a9b60/decision");
  render(<Story decision={nowhere} />);
  const providers = within(screen.getByText("Providers").parentElement as HTMLElement).getAllByRole("listitem");
  expect(providers.map((line) => /Skipped\./.test(line.textContent ?? ""))).toEqual([true, true]);
});

test("a refused request is found by its ID though no list has it", async () => {
  const id = "019b76da-a800-79dd-84e4-61268c8034f5";
  expect(requestIdIn(`request == "${id}"`)).toBe(id);
  expect(requestIdIn(`  ${id} `)).toBe(id);
  expect(requestIdIn(`request == "${id}" && status == 429`)).toBeUndefined();
  expect(requestIdIn("status == 429")).toBeUndefined();
  expect(get<UsageEventList>(`/api/v1/usage/events?q=${encodeURIComponent(`request == "${id}"`)}`).items).toEqual([]);

  render(<RefusedById id={id} otherwise={<p>nothing here</p>} />);
  expect(await screen.findByText("The gateway refused this request before it started")).toBeTruthy();
  expect(screen.queryByText("nothing here")).toBeNull();
  cleanup();

  // An ID the gateway doesn't know, and one of a request that ran, fall back to the usual words.
  render(<RefusedById id="019b76da-0000-7000-8000-000000000000" otherwise={<p>nothing here</p>} />);
  expect(await screen.findByText("nothing here")).toBeTruthy();
});
