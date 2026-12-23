// Invented usage for the mock API: about five weeks of sessions up to now.
// The same seed gives the same data, apart from the clock.

import type {
  AuditEntry,
  Break,
  ClientGrant,
  Grant,
  Model,
  ModelPrice,
  ModelRoute,
  Session,
  ShadowReport,
  ToolReview,
  ToolServer,
  Upstream,
  UsageEvent,
  User,
} from "../src/lib/api/types.gen.ts";
import { emptyUsage } from "../src/lib/usage.ts";
import { type MockRefusal, stageFailures, stageRefusals } from "./health.ts";
import { uuid7 } from "./ids.ts";
import { stageClientGrants } from "./tool-clients.ts";
import { type MockControl, stageControl } from "./tool-control.ts";
import { stageReviews, stageTools } from "./tools.ts";

/** A small random generator with a seed (mulberry32). */
function randomFrom(seed: number): () => number {
  let state = seed;
  return () => {
    state = (state + 0x6d2b79f5) | 0;
    let mixed = Math.imul(state ^ (state >>> 15), 1 | state);
    mixed = (mixed + Math.imul(mixed ^ (mixed >>> 7), 61 | mixed)) ^ mixed;
    return ((mixed ^ (mixed >>> 14)) >>> 0) / 4294967296;
  };
}

const day = 86_400_000;
const minute = 60_000;

// Dollars per million tokens: input, output. Invented, like everything here.
const modelTable: { name: string; displayName: string; price: [number, number]; upstream: string; weight: number }[] = [
  { name: "claude-opus-5-5", displayName: "Claude Opus 5.5", price: [5, 25], upstream: "bedrock", weight: 5 },
  { name: "claude-sonnet-5-5", displayName: "Claude Sonnet 5.5", price: [3, 15], upstream: "bedrock", weight: 8 },
  { name: "claude-haiku-5-5", displayName: "Claude Haiku 5.5", price: [1, 5], upstream: "bedrock", weight: 4 },
  { name: "claude-fable-5-2", displayName: "Claude Fable 5.2", price: [10, 50], upstream: "bedrock-zdr", weight: 1 },
  { name: "gpt-6.2-sol", displayName: "GPT-6.2 Sol", price: [2.5, 15], upstream: "bedrock", weight: 5 },
  { name: "gpt-6.1-sol", displayName: "GPT-6.1 Sol", price: [2, 12], upstream: "foundry-gpt", weight: 2 },
  { name: "gpt-6-luna", displayName: "GPT-6 Luna", price: [0.5, 3], upstream: "bedrock", weight: 2 },
  { name: "deepseek-v4-pro", displayName: "DeepSeek V4 Pro", price: [0.6, 2.4], upstream: "foundry-models", weight: 1 },
  { name: "grok-4.7", displayName: "Grok 4.7", price: [2, 10], upstream: "foundry-models", weight: 0.4 },
];

const about: Record<string, string> = {
  "claude-opus-5-5": "For hard problems and large changes across a codebase.",
  "claude-sonnet-5-5": "Fast and capable. The everyday model for coding and agents.",
  "claude-haiku-5-5": "The cheapest and fastest Claude, for small tasks and sub-agents.",
  "claude-fable-5-2": "Anthropic's most capable model, for the hardest reasoning and long agentic work.",
  "gpt-6.2-sol": "OpenAI's flagship for coding in Codex.",
  "gpt-6.1-sol": "The previous GPT flagship. Fills the Bedrock quota first, then Azure.",
  "gpt-6-luna": "A small, cheap GPT for simple and high-volume work.",
  "deepseek-v4-pro": "An open-weight model for bulk work where cost matters most.",
  "grok-4.7": "xAI's model, with a live view of the web.",
};

const vendors: [string, string][] = [
  ["claude", "Anthropic"],
  ["gpt", "OpenAI"],
  ["deepseek", "DeepSeek"],
  ["grok", "xAI"],
];

const kinds: Record<string, { type: string; residency: string; retention: string }> = {
  bedrock: { type: "bedrock", residency: "eu", retention: "none" },
  "bedrock-zdr": { type: "bedrock", residency: "eu", retention: "none" },
  "foundry-claude": { type: "foundry", residency: "eu", retention: "30 days" },
  "foundry-gpt": { type: "foundry", residency: "eu", retention: "none" },
  "foundry-models": { type: "foundry", residency: "global", retention: "30 days" },
};

function routeOf(name: string, first: string, price: ModelPrice, operator: boolean): ModelRoute[] {
  const second = name.startsWith("claude-fable")
    ? []
    : name.startsWith("claude")
      ? ["foundry-claude"]
      : name === "gpt-6.1-sol"
        ? ["bedrock"]
        : [];
  const order = name === "gpt-6.1-sol" ? ["bedrock", "foundry-gpt"] : [first, ...second];
  return order.map((upstream, index) => ({
    upstream,
    ...kinds[upstream],
    formats: name.startsWith("claude") ? ["messages"] : ["responses", "chat"],
    price,
    ...(operator ? { modelId: `${kinds[upstream].type === "bedrock" ? "eu." : ""}${name}${index ? "-2" : ""}` } : {}),
    ...(operator && name === "gpt-6.1-sol" && upstream === "bedrock"
      ? { pool: { model: name, used: 1_640_000, limit: 2_000_000, configuredLimit: 2_000_000 } }
      : {}),
  }));
}

/** The hub as one person sees it. Viewers and admins also see where a model runs. */
export function modelsFor(role: string, everything: boolean, now: number): Model[] {
  const operator = role !== "user";
  const list: Model[] = modelTable.map(({ name, displayName, price: [input, output], upstream }) => {
    const price: ModelPrice = { input, output, cacheRead: input / 10, cacheWrite: input * 1.25 };
    if (name === "claude-sonnet-5-5") {
      price.tiers = [
        {
          aboveInputTokens: 200_000,
          input: input * 2,
          output: output * 1.5,
          cacheRead: input / 5,
          cacheWrite: input * 2.5,
        },
      ];
    }
    const claude = name.startsWith("claude");
    const locked = name === "claude-fable-5-2" && role === "user";
    const route = routeOf(name, upstream, price, operator);
    if (name === "claude-opus-5-5") route[0].skippedUntil = new Date(now + 4 * minute).toISOString();
    return {
      name,
      displayName,
      description: about[name],
      vendor: vendors.find(([prefix]) => name.startsWith(prefix))?.[1],
      aliases: name === "claude-sonnet-5-5" ? ["sonnet", "claude-sonnet-latest"] : undefined,
      allowed: !locked,
      everyone: name !== "claude-fable-5-2" && name !== "grok-4.7",
      grantedTo:
        name === "claude-fable-5-2" ? ["research", "platform"] : name === "grok-4.7" ? ["engineering"] : undefined,
      contextWindow: claude ? 1_000_000 : 400_000,
      maxOutput: claude ? 128_000 : 64_000,
      price,
      formats: claude ? ["messages", "responses", "chat"] : ["responses", "chat", "messages"],
      webSearch: claude || name === "grok-4.7",
      retires: name === "gpt-6.1-sol" ? new Date(now + 41 * day).toISOString().slice(0, 10) : undefined,
      route,
    };
  });
  list.push({
    name: "auto",
    displayName: "Auto",
    description: "Picks a model by the first request of a conversation, and stays with it.",
    allowed: true,
    everyone: true,
    auto: {
      default: "claude-sonnet-5-5",
      rules: [
        { model: "claude-haiku-5-5", maxPromptBytes: 2_000, tools: false },
        { model: "claude-opus-5-5", effort: ["high", "xhigh", "max"] },
      ],
    },
    formats: ["messages", "responses", "chat"],
  });
  // An alias that the operator lists as an entry of its own. It carries what its model has.
  const sonnet = list.find(({ name }) => name === "claude-sonnet-5-5");
  if (sonnet) list.push({ ...sonnet, name: "sonnet", displayName: "sonnet", aliases: undefined, aliasOf: sonnet.name });
  return everything ? list : list.filter(({ allowed }) => allowed);
}

const names = [
  "Eva Example",
  "Max Sample",
  "Ada Placeholder",
  "Noor Testcase",
  "Liam Fixture",
  "Mia Dummy",
  "Ravi Stub",
  "Chen Mockup",
  "Olga Specimen",
  "Jonas Template",
  "Sara Pattern",
  "Tomas Draft",
  "Yuki Example",
  "Ines Sample",
  "Paul Placeholder",
  "Lea Testcase",
  "Omar Fixture",
  "Nina Dummy",
  "Igor Stub",
  "Anna-Katharina von Beispielhausen",
];

// The status the client gets and the gateway's short code, by how often they
// happen. These are requests that started and then failed. A request the
// gateway refuses before it starts (a used-up budget, an unknown model)
// leaves no event: `stageRefusals` counts those.
const failures: [number, number, string][] = [
  [0.006, 529, "upstream_529"],
  // A secret found in the prompt, after the request began.
  [0.008, 403, "refused_403"],
  [0.011, 400, "upstream_400"],
  [0.0117, 500, "refused_500"],
  [0.0135, 502, "upstream_stream_broke_off"],
];

// One tool carries nearly all of the work, and a few are barely used.
const clients: [string, number][] = [
  ["claude-code", 0.9],
  ["codex", 0.06],
  ["opencode", 0.02],
  ["cursor", 0.012],
  ["python-sdk", 0.006],
  ["curl", 0.002],
];

const clientVersions: Record<string, string> = {
  "claude-code": "2.1.350",
  codex: "0.142.0",
  opencode: "1.19.2",
  cursor: "3.4.1",
  "python-sdk": "0.98.0",
  curl: "8.17.0",
};

const groupSets = [["engineering"], ["engineering", "security"], ["engineering"], ["sales"], ["design", "engineering"]];

export interface MockData {
  now: number;
  events: UsageEvent[];
  sessions: Session[];
  users: User[];
  grants: Grant[];
  audit: AuditEntry[];
  upstreams: Upstream[];
  reports: ShadowReport[];
  breaks: Break[];
  refusals: MockRefusal[];
  tools: ToolServer[];
  reviews: Record<string, ToolReview>;
  control: MockControl;
  /** Programs people allowed to use a server in their name. */
  clientGrants: ClientGrant[];
  /** Requests of programs somebody answered. */
  answered: Set<string>;
}

function hashText(text: string): number {
  let hash = 7;
  for (const letter of text) hash = (hash * 31 + letter.charCodeAt(0)) % 0xffffffff;
  return hash;
}

/** A Codex conversation whose subagents the gateway knows by name and by parent. */
export const codexSession = "0198c2d4-5a10-7c3e-9b41-6f2d8e7a1c05";
/** One from before the gateway knew Codex subagents: every request is the main agent's, and some overlap. */
export const codexSessionWithoutAgents = "0198b7a1-22f4-7d09-8e63-b05c4a9f3d17";

interface Step {
  /** Seconds after the conversation began. */
  after: number;
  seconds: number;
  /** Index into `agents`. Missing for the main agent. */
  by?: number;
  small?: boolean;
}

/**
 * Two conversations written out by hand, so the lanes are the same on every
 * run: a main agent that starts an explorer and a worker, the worker starts
 * one of its own, and a review runs at the end.
 */
function codexSessions(user: User, now: number): { session: Session; events: UsageEvent[] }[] {
  const random = randomFrom(20261220);
  const thread = (tail: string) =>
    `0198c2d4-5b${tail.slice(0, 2)}-7${tail.slice(2, 5)}-a${tail.slice(5, 8)}-${tail.slice(8)}`;
  const explorer = thread("3e91f04c7d2ab6159e03");
  const worker = thread("3f02a7b81c5de940f6a2");
  const tests = thread("41c8d96e03fa7b25c1d8");
  const review = thread("47a05b3cf8e12d7964be");
  const agents = [
    { agent: explorer, agentName: "/root/explorer" },
    { agent: worker, agentName: "/root/worker" },
    { agent: tests, agentName: "/root/worker/tests", agentParent: worker },
    { agent: review, agentName: "review" },
  ];
  const steps: Step[] = [
    { after: 0, seconds: 14 },
    { after: 16, seconds: 9 },
    { after: 27, seconds: 11, by: 0, small: true },
    { after: 28, seconds: 16, by: 1 },
    { after: 30, seconds: 6 },
    { after: 40, seconds: 8, by: 0, small: true },
    { after: 46, seconds: 12, by: 1 },
    { after: 50, seconds: 7, by: 0, small: true },
    { after: 60, seconds: 9, by: 2, small: true },
    { after: 61, seconds: 13, by: 1 },
    { after: 71, seconds: 5, by: 2, small: true },
    { after: 77, seconds: 10, by: 2, small: true },
    { after: 78, seconds: 8, by: 1 },
    { after: 90, seconds: 12 },
    { after: 104, seconds: 18, by: 3 },
    { after: 124, seconds: 9, by: 3 },
    { after: 136, seconds: 7 },
  ];

  const build = (id: string, start: number, named: boolean) => {
    const own = steps.map(({ after, seconds, by, small }, index): UsageEvent => {
      const model = modelTable[small ? 6 : 4];
      const time = start + after * 1_000;
      const usage = emptyUsage();
      usage.input = 400 + index * 90;
      usage.cacheRead = index === 0 ? 0 : 9_000 + index * 1_400;
      usage.cacheWrite = index === 0 ? 11_000 : 600;
      usage.output = seconds * 70;
      const [input, output] = model.price;
      return {
        cursor: 0,
        requestId: uuid7(time, random),
        startedAt: new Date(time).toISOString(),
        user: user.id,
        userName: user.name,
        groups: user.groups,
        client: "codex",
        clientVersion: clientVersions.codex ?? "1.0.0",
        session: id,
        ...(named && by !== undefined ? agents[by] : {}),
        endpoint: "/v1/responses",
        requestedModel: model.name,
        model: model.name,
        upstream: model.upstream,
        retention: "standard",
        status: 200,
        firstByteMillis: 900 + ((index * 370) % 2_100),
        durationMillis: seconds * 1_000,
        attempts: 1,
        usage,
        costMicros: Math.round(
          usage.input * input + usage.output * output + usage.cacheRead * input * 0.1 + usage.cacheWrite * input * 1.25,
        ),
        kind: "final",
      };
    });
    const session: Session = {
      id,
      user: user.id,
      userName: user.name,
      client: "codex",
      models: [...new Set(own.map((event) => event.model))],
      startedAt: own[0].startedAt,
      endedAt: new Date(
        Math.max(...own.map((event) => Date.parse(event.startedAt) + event.durationMillis)),
      ).toISOString(),
      requests: own.length,
      errors: 0,
      usage: emptyUsage(),
      costMicros: 0,
    };
    return { session, events: own };
  };

  return [
    build(codexSession, now - 5 * 60 * minute, true),
    build(codexSessionWithoutAgents, now - 26 * 60 * minute, false),
  ];
}

export const me = "entra:00000000-0000-4000-8000-000000000001";

export function generateData(now: number): MockData {
  const random = randomFrom(20261201);
  const between = (low: number, high: number) => low + random() * (high - low);
  const pick = <T>(list: readonly T[]): T => list[Math.floor(random() * list.length)];
  const hex = (length: number) => Array.from({ length }, () => Math.floor(random() * 16).toString(16)).join("");
  const at = (time: number) => new Date(time).toISOString();

  const pickClient = () => {
    let left = random();
    for (const [name, share] of clients) {
      left -= share;
      if (left <= 0) return name;
    }
    return clients[0][0];
  };
  const pickModel = (client: string) => {
    // Codex only speaks to GPT, and the small tools are used for small things.
    const small = ["cursor", "python-sdk", "curl"].includes(client);
    const usable = modelTable.filter(
      (model) => (client !== "codex" || model.name.startsWith("gpt")) && (!small || model.price[0] <= 1),
    );
    let left = random() * usable.reduce((sum, model) => sum + model.weight, 0);
    for (const model of usable) {
      left -= model.weight;
      if (left <= 0) return model;
    }
    return usable[0];
  };

  const users: User[] = names.map((name, index) => ({
    id: index === 0 ? me : `entra:${String(index + 1).padStart(8, "0")}-0000-4000-8000-${hex(12)}`,
    name,
    groups: index === 0 ? ["admin", "engineering"] : groupSets[index % groupSets.length],
    firstSeen: at(now - between(40, 200) * day),
    lastSeen: at(now - between(0, 3) * day),
    blocked: false,
    estimatedRequests: index === 6 ? 184 : Math.floor(between(0, 6)),
    source: "both",
    active: true,
    provisionedGroups: [],
    externalId: `00000000-0000-4000-9000-${String(index + 1).padStart(12, "0")}`,
    userName: `${name.toLowerCase().replaceAll(" ", ".")}@example.com`,
  }));
  users.push({
    source: "signIn",
    active: true,
    provisionedGroups: [],
    id: "github-actions:example-org/example-repo",
    name: "example-org/example-repo",
    groups: ["ci"],
    firstSeen: at(now - 80 * day),
    lastSeen: at(now - 20 * minute),
    blocked: false,
    estimatedRequests: 0,
  });
  users[11].blocked = true;
  users[11].blockReason = "Laptop reported lost. Waiting for IT.";

  const events: UsageEvent[] = [];
  const sessions: Session[] = [];

  const addSession = (user: User, start: number, size: number) => {
    const client = user.groups.includes("ci") ? "claude-code" : pickClient();
    const id = `${hex(8)}-${hex(4)}-4${hex(3)}-a${hex(3)}-${hex(12)}`;
    const mainModel = pickModel(client);
    const own: UsageEvent[] = [];

    const addTurns = (agent: string | undefined, from: number, turns: number, model: typeof mainModel): number => {
      let time = from;
      let context = between(12_000, 30_000);
      for (let turn = 0; turn < turns && time < now - minute; turn++) {
        const fresh = between(300, 6_000);
        const usage = emptyUsage();
        usage.input = Math.round(fresh * 0.2);
        // The first turn and one after a long pause have to write the cache.
        const cold = turn === 0 || random() < 0.06;
        usage.cacheRead = cold ? 0 : Math.round(context);
        usage.cacheWrite = Math.round(cold ? context + fresh : fresh);
        usage.output = Math.round(between(80, 1_800) * (random() < 0.1 ? 4 : 1));
        context += fresh + usage.output;

        const failure = random();
        const [, status, code] = failures.find(([below]) => failure < below) ?? [1, 200, undefined];
        const ok = status === 200;
        const firstByte = Math.round(ok ? between(700, 4_200) : between(30, 400));
        const length = Math.round(ok ? firstByte + usage.output * between(9, 22) : firstByte + 5);
        const [input, output] = model.price;
        const cost = Math.round(
          usage.input * input + usage.output * output + usage.cacheRead * input * 0.1 + usage.cacheWrite * input * 1.25,
        );
        const partial = ok && random() < 0.01;

        own.push({
          cursor: 0,
          requestId: uuid7(time, random),
          startedAt: at(time),
          user: user.id,
          userName: user.name,
          groups: user.groups,
          client,
          clientVersion: clientVersions[client] ?? "1.0.0",
          session: id,
          agent,
          endpoint: client === "codex" ? "/v1/responses" : "/v1/messages",
          // A build pipeline marks its requests.
          tags: client === "python-sdk" ? ["ci"] : undefined,
          requestedModel: model.name === "claude-opus-5-5" && random() < 0.2 ? "claude-opus-5" : model.name,
          model: model.name,
          upstream:
            model.name.startsWith("claude") && model.upstream === "bedrock" && random() < 0.07
              ? "foundry-claude"
              : model.upstream,
          retention: model.name.includes("fable") ? "none" : "standard",
          status,
          error: code,
          firstByteMillis: firstByte,
          durationMillis: length,
          attempts: status === 529 ? 3 : random() < 0.006 ? 2 : 1,
          usage: ok ? usage : emptyUsage(),
          costMicros: ok ? cost : 0,
          kind: partial ? "partial" : random() < 0.005 ? "estimated" : "final",
          findings:
            random() < 0.015
              ? [
                  pick([
                    {
                      decision: "flag",
                      reason: "secret_found",
                      rule: "policies/secrets/main.sigil:12",
                      detector: "aws-key",
                    },
                    { decision: "flag", reason: "client_too_old", rule: "policies/request/main.sigil:5" },
                  ]),
                ]
              : undefined,
        });
        time += length + between(400, 9_000) + (agent ? 0 : random() < 0.12 ? between(3, 40) * minute : 0);
      }
      return time;
    };

    let time = start;
    let left = size;
    while (left > 0) {
      const turns = Math.min(left, 3 + Math.floor(random() * 10));
      const startedAgents = time;
      time = addTurns(undefined, time, turns, mainModel);
      left -= turns;
      if (client === "claude-code" && size > 12 && random() < 0.45) {
        const helper = modelTable[random() < 0.6 ? 2 : 1];
        const ends = Array.from({ length: 1 + Math.floor(random() * 3) }, (_, index) =>
          addTurns(`agent-${hex(6)}`, startedAgents + (index + 1) * 1_500, 2 + Math.floor(random() * 8), helper),
        );
        time = Math.max(time, ...ends);
      }
    }
    if (own.length === 0) return;

    own.sort((left, right) => Date.parse(left.startedAt) - Date.parse(right.startedAt));
    events.push(...own);
    const session: Session = {
      id,
      user: user.id,
      userName: user.name,
      client,
      models: [...new Set(own.map((event) => event.model))],
      startedAt: own[0].startedAt,
      endedAt: at(Math.max(...own.map((event) => Date.parse(event.startedAt) + event.durationMillis))),
      requests: own.length,
      errors: own.filter((event) => event.status >= 400).length,
      usage: emptyUsage(),
      costMicros: 0,
    };
    for (const event of own) {
      session.costMicros += event.costMicros;
      for (const field of Object.keys(session.usage) as (keyof typeof session.usage)[]) {
        session.usage[field] += event.usage[field];
      }
    }
    sessions.push(session);
  };

  for (const [index, user] of users.entries()) {
    const perDay = index === 0 ? 2.6 : between(0.2, 1.6);
    for (let offset = 34; offset >= 0; offset--) {
      const midnight = Math.floor(now / day) * day - offset * day;
      const weekend = [0, 6].includes(new Date(midnight).getUTCDay());
      const rounds = Math.floor(perDay * (weekend ? 0.15 : 1) + random());
      for (let round = 0; round < rounds; round++) {
        const start = midnight + between(7, 18) * 60 * minute;
        if (start < now - 5 * minute) addSession(user, start, Math.ceil(between(2, 45) * (random() < 0.15 ? 2 : 1)));
      }
    }
  }
  addSession(users[0], now - 95 * minute, 48);

  const breaks = stageFailures(events, users, now, random);
  const refusals = stageRefusals(now, random);
  for (const session of codexSessions(users[0], now)) {
    events.push(...session.events);
    sessions.push(session.session);
  }
  // The staging changed what some requests cost, so the conversations add up again.
  const bySession = Map.groupBy(events, (event) => event.session ?? "");
  for (const session of sessions) {
    const own = bySession.get(session.id) ?? [];
    session.errors = own.filter((event) => event.status >= 400).length;
    session.costMicros = own.reduce((sum, event) => sum + event.costMicros, 0);
    session.usage = emptyUsage();
    for (const event of own) {
      for (const field of Object.keys(session.usage) as (keyof typeof session.usage)[]) {
        session.usage[field] += event.usage[field];
      }
    }
  }
  events.sort((left, right) => Date.parse(left.startedAt) - Date.parse(right.startedAt));
  for (const [index, event] of events.entries()) event.cursor = index + 1;
  for (const user of users)
    user.lastSeen = events.findLast((event) => event.user === user.id)?.startedAt ?? user.lastSeen;
  sessions.sort((left, right) => Date.parse(right.startedAt) - Date.parse(left.startedAt));

  const nextMonday = (() => {
    const date = new Date(now);
    date.setUTCHours(0, 0, 0, 0);
    date.setUTCDate(date.getUTCDate() + ((8 - date.getUTCDay()) % 7 || 7));
    return date.getTime();
  })();

  const grants: Grant[] = [
    {
      id: uuid7(now - 1.2 * day, random),
      user: me,
      budget: "weekly",
      amountMicros: 100_000_000,
      reason: "Migration of the billing service",
      createdBy: users[2].id,
      createdAt: at(now - 1.2 * day),
      expiresAt: at(nextMonday),
    },
    {
      id: uuid7(now - 2.1 * day, random),
      user: users[4].id,
      budget: "fable-weekly",
      amountMicros: 40_000_000,
      reason: "Security review this week",
      createdBy: me,
      createdAt: at(now - 2.1 * day),
      expiresAt: at(nextMonday),
    },
  ];

  const audit: AuditEntry[] = [
    {
      at: at(now - 1.2 * day),
      actor: users[2].id,
      action: "grant.create",
      target: me,
      details: { budget: "weekly", amount: "$100.00", reason: grants[0].reason },
    },
    {
      at: at(now - 1.5 * day),
      actor: me,
      action: "user.block",
      target: users[11].id,
      details: { reason: users[11].blockReason ?? "" },
    },
    {
      at: at(now - 2.1 * day),
      actor: me,
      action: "grant.create",
      target: users[4].id,
      details: { budget: "fable-weekly", amount: "$40.00", reason: grants[1].reason },
    },
    {
      at: at(now - 3.4 * day),
      actor: users[2].id,
      action: "shadow.start",
      target: "candidate",
      details: { mode: "replay", sample: "10%", duration: "1h" },
    },
    ...Array.from({ length: 40 }, (_, index): AuditEntry => {
      const blocked = index % 4 === 1;
      return {
        at: at(now - (5 + index * 1.7) * day),
        actor: index % 3 ? me : users[2].id,
        action: blocked ? "user.unblock" : "grant.create",
        target: users[3 + (index % 12)].id,
        details: blocked ? undefined : { budget: "weekly", amount: "$50.00", reason: "Release week" },
      };
    }),
  ];

  // Every provider here stands for a real one. `mock_fake=1` turns one into a development fake.
  const upstreams: Upstream[] = (
    [
      {
        name: "bedrock",
        type: "bedrock",
        residency: "global",
        retention: "standard",
        provenBy: "The account's retention mode, read from AWS",
        provenAt: at(now - 2 * minute),
        skipped: [
          { model: "gpt-6-luna", until: at(now + 1.4 * minute) },
          { model: "claude-opus-5-5", until: at(now + 4 * minute) },
        ],
        pools: [
          { model: "gpt-6.1-sol", used: 1_210_000, limit: 2_000_000, configuredLimit: 2_000_000 },
          { model: "claude-opus-5-5", used: 3_480_000, limit: 4_000_000, configuredLimit: 4_000_000 },
          { model: "gpt-6.2-sol", used: 1_950_000, limit: 2_000_000, configuredLimit: 3_000_000 },
        ],
      },
      {
        name: "bedrock-zdr",
        type: "bedrock",
        residency: "global",
        retention: "none",
        provenBy: "The account's retention mode, read from AWS",
        provenAt: at(now - 2 * minute),
      },
      {
        name: "foundry-claude",
        type: "foundry",
        residency: "global",
        retention: "standard",
        provenAt: at(now - 40 * minute),
      },
      { name: "foundry-decision", type: "foundry", residency: "global", retention: "standard" },
      {
        name: "foundry-gpt",
        type: "foundry",
        residency: "global",
        retention: "standard",
        provenAt: at(now - 1 * minute),
        pools: [{ model: "gpt-6.1-sol", used: 92_000, limit: 1_000_000, configuredLimit: 1_000_000 }],
      },
      {
        name: "foundry-models",
        type: "foundry",
        residency: "global",
        retention: "standard",
        provenAt: at(now - 5 * minute),
      },
    ] satisfies Omit<Upstream, "mock">[]
  ).map((upstream) => ({ ...upstream, mock: false }));

  const examples = () => Array.from({ length: 3 }, () => pick(events).requestId);
  const reports: ShadowReport[] = [
    {
      run: {
        id: uuid7(now - 22 * minute, random),
        tag: "candidate",
        mode: "replay",
        samplePercent: 10,
        startedBy: me,
        startedAt: at(now - 22 * minute),
        endsAt: at(now + 38 * minute),
      },
      compared: 15_204,
      identical: 15_204,
      dropped: 0,
      failed: 0,
      differences: [],
    },
    {
      run: {
        id: uuid7(now - 3.4 * day, random),
        tag: "candidate",
        mode: "replay",
        samplePercent: 10,
        startedBy: users[2].id,
        startedAt: at(now - 3.4 * day),
        endsAt: at(now - 3.4 * day + 60 * minute),
      },
      compared: 41_200,
      identical: 41_163,
      dropped: 12,
      failed: 2,
      differences: [
        { type: "policy", summary: "allow -> deny client_too_old", count: 31, examples: examples() },
        { type: "cost", summary: "gpt-6.2-sol, +4.1% average", count: 6, examples: examples() },
      ],
    },
  ];

  // What the identity provider says, added last so nothing above changes with it.
  const groupId = (name: string) => `00000000-0000-4000-a000-${hashText(name).toString(16).padStart(12, "0")}`;
  for (const [index, user] of users.entries()) {
    if (user.source !== "both") continue;
    // `admin` stays a role of the token: the identity provider sends no group of that name.
    user.provisionedGroups = user.groups
      .filter((name) => name !== "admin")
      .map((name) => ({ id: groupId(name), name }));
    user.lastSync = at(now - (3 + (index % 9)) * day);
  }
  // Left the company: the account is off, the requests they sent stay.
  users[9].active = false;
  users[9].lastSync = at(now - 2 * day);
  for (const [index, name] of ["Ines Newcomer", "Tomas Newcomer"].entries()) {
    users.push({
      id: `scim:00000000-0000-4000-b000-${String(index + 1).padStart(12, "0")}`,
      source: "scim",
      active: true,
      provisionedGroups: [{ id: groupId("engineering"), name: "engineering" }],
      externalId: `00000000-0000-4000-9000-${String(900 + index).padStart(12, "0")}`,
      userName: `${name.toLowerCase().replaceAll(" ", ".")}@example.com`,
      lastSync: at(now - (index + 1) * day),
      name,
      groups: [],
      blocked: false,
      estimatedRequests: 0,
    });
  }

  const tools = stageTools(now);
  return {
    now,
    events,
    sessions,
    users,
    grants,
    audit,
    upstreams,
    reports,
    breaks,
    refusals,
    tools,
    reviews: stageReviews(now),
    control: stageControl(now, users, tools),
    clientGrants: stageClientGrants(now, me, users, tools),
    answered: new Set(),
  };
}

export const configYAML = `server:
  publicURL: "https://ai.example.com"
  maxBodyMiB: 64
  maxConcurrentPerUser: 20
auth:
  issuers:
    - name: entra
      issuer: "https://login.example.com/v2.0"
      audiences: ["aigw"]
      userClaim: oid
      groupsClaim: roles
  adminGroups: [admin]
  viewerGroups: [viewer]
upstreams:
  bedrock:
    type: bedrock
    region: us-east-1
    quota: { source: auto, newSessionsUntil: 80%, runningSessionsUntil: 95% }
  bedrock-zdr:
    type: bedrock
    region: us-east-1
  foundry-gpt: { type: foundry, resource: example-gpt, residency: global }
routes:
  - { models: ["claude-fable-*"], upstreams: [bedrock-zdr] }
  - { models: ["claude-*"], upstreams: [bedrock, foundry-claude] }
  - { models: [gpt-6.1-sol], upstreams: [bedrock, foundry-gpt] }
dataPolicies:
  - { models: ["claude-fable-*"], retention: none }
modelAccess:
  grants:
    - { group: engineering, models: [general] }
    - { group: security, models: [general, restricted] }
    - { group: platform, models: [restricted] }
budgets:
  - name: session
    window: { type: session, duration: 5h }
    default: 25
  - name: weekly
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 150
    limits:
      - { group: engineering, limit: 600 }
      - { user: user-a@example.com, limit: 5000 }
  - name: fable-weekly
    models: fable
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 40
secrets: { mode: flag }
telemetry: { content: none }
`;
