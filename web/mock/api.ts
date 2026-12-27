// The gateway's API with invented data. It follows the contract in
// web/README.md, including the filter language, so the real server can be
// compared with it. Cookies switch it into other states, see the README.

import type {
  AuditEntry,
  AuditList,
  Budget,
  BudgetList,
  ClientAuthorization,
  ClientGrant,
  ClientGrantList,
  ClientRedirect,
  Config,
  Decision,
  Discovery,
  FilterPropertyList,
  Grant,
  GrantList,
  GroupDetail,
  GroupList,
  Me,
  ModelList,
  PersonConnectionList,
  RefusedRequestList,
  SessionDetail,
  SessionList,
  ShadowReportList,
  StoredContent,
  ToolApproval,
  ToolCallList,
  ToolConnectionEnd,
  ToolConnectionStart,
  ToolControl,
  ToolDisconnection,
  ToolReview,
  ToolServer,
  ToolServerList,
  ToolSessionList,
  ToolStop,
  UpstreamList,
  UsageEvent,
  UsageEventList,
  UsageSummary,
  UsageSummaryRow,
  UserList,
} from "../src/lib/api/types.gen.ts";
import { emptyUsage } from "../src/lib/usage.ts";
import { configYAML, generateData, type MockData, me, modelsFor } from "./data.ts";
import { contentOf, decisionOf } from "./decision.ts";
import { FilterError, matchesEvent, matchesSession, parseFilter, properties } from "./filter.ts";
import { healthReport } from "./health.ts";
import { uuid7 } from "./ids.ts";
import { refusalsOf, refusedDecision } from "./refusals.ts";
import { stageCalls } from "./tool-calls.ts";
import { authorizationOf } from "./tool-clients.ts";
import { controlState, disconnect, stopFor } from "./tool-control.ts";
import { approveTools, checkTools, endConnection, revokeTool, startConnection } from "./tools.ts";

export interface MockRequest {
  method: string;
  url: URL;
  cookies: Record<string, string>;
  csrf: boolean;
  body: Record<string, unknown>;
}

export interface MockResponse {
  status: number;
  body?: unknown;
}

class Failure extends Error {
  readonly status: number;
  readonly advice: string[];
  readonly code?: string;

  constructor(status: number, message: string, advice: string[], code?: string) {
    super(message);
    this.status = status;
    this.advice = advice;
    this.code = code;
  }
}

/** Where the mock's configuration names each group. */
const usedBy: Record<string, string[]> = {
  admin: ["auth.adminGroups"],
  engineering: ["access access/main.sigil:21", "budget budget/main.sigil:10"],
  platform: ["access access/main.sigil:29"],
  security: ["access access/main.sigil:25"],
};

/** Every group with its people: the ones the identity provider sent, then the roles only tokens name. */
function groupsOf(data: MockData): GroupDetail[] {
  const groups = new Map<string, GroupDetail>();
  const add = (group: Omit<GroupDetail, "members" | "people" | "usedBy">) => {
    const known = groups.get(group.name);
    if (known) return known;
    const made = { ...group, members: 0, people: [], usedBy: usedBy[group.name] ?? [] };
    groups.set(group.name, made);
    return made;
  };
  const sync = new Date(data.now - 3 * day).toISOString();
  for (const user of data.users) {
    for (const { id, name } of user.provisionedGroups) {
      const group = add({ id, externalId: id.replace("-a000-", "-c000-"), name, source: "scim", lastSync: sync });
      group.people.push({ id: user.id, name: user.name ?? user.id, active: user.active });
    }
  }
  // Sent by the identity provider with nobody assigned to it yet.
  add({
    id: "00000000-0000-4000-a000-0000000000ff",
    externalId: "00000000-0000-4000-c000-0000000000ff",
    name: "platform",
    source: "scim",
    lastSync: sync,
  });
  for (const user of data.users) {
    // A group from tokens only counts people who sent a request.
    if (!user.firstSeen) continue;
    for (const name of user.groups) {
      if (user.provisionedGroups.some((group) => group.name === name)) continue;
      const group = add({ id: `token:${name}`, name, source: "token" });
      group.people.push({ id: user.id, name: user.name ?? user.id, active: user.active });
    }
  }
  return [...groups.values()]
    .map((group) => ({
      ...group,
      members: group.people.length,
      people: group.people.sort((left, right) => left.name.localeCompare(right.name)),
    }))
    .sort((left, right) => left.name.localeCompare(right.name));
}

/** How long the mock gateway keeps what a request carried. */
const keptHours = 72;

const pageSize = 50;
const day = 86_400_000;

export function createMock(now: () => number = Date.now): (request: MockRequest) => MockResponse {
  const data = generateData(now());

  return (request) => {
    try {
      return { status: 200, body: route(data, request, now()) };
    } catch (cause) {
      if (cause instanceof FilterError) {
        return {
          status: 400,
          body: { message: cause.message, advice: ["Correct the filter. Press ? for the syntax."] },
        };
      }
      if (!(cause instanceof Failure)) throw cause;
      return {
        status: cause.status,
        body: { message: cause.message, advice: cause.advice, ...(cause.code ? { code: cause.code } : {}) },
      };
    }
  };
}

/** A server the person signs in to themselves. */
function personal(data: MockData, key: string): ToolServer {
  const server = data.tools.find((tool) => tool.key === key);
  if (!server) {
    throw new Failure(404, `There is no MCP server "${key}" that you can use.`, [
      "Run `aigw mcp list` to see the servers you can use.",
      "Ask an administrator if one is missing.",
    ]);
  }
  if (server.signIn !== "personal") {
    throw new Failure(409, `The MCP server "${key}" needs no sign-in from you.`, ["It is ready to use."]);
  }
  return server;
}

/** What administrators do with the tools of a server. */
function reviewTools(data: MockData, request: MockRequest, path: string[], now: number): unknown {
  const [, , key, , fourth, fifth] = path;
  const review = data.reviews[key];
  const server = data.tools.find((tool) => tool.key === key);
  if (!review) {
    throw new Failure(404, `The MCP server "${key}" has no pinned tools, or doesn't exist.`, [
      "Run `aigw mcp list` to see the servers.",
      "A server with `tools: open` has nothing to approve.",
    ]);
  }
  if (request.method === "GET") return review satisfies ToolReview;
  if (request.method === "DELETE" && fifth === "approval") {
    const revocation = revokeTool(review, server, fourth, me, now);
    if (revocation.revoked) record(data, now, "mcp.tools.revoke", key, { tools: fourth });
    return revocation;
  }
  if (fourth === "check") {
    // The gateway asks a server people sign in to as the administrator who looks.
    if (server?.signIn === "personal" && server.status !== "connected") {
      throw new Failure(
        409,
        `The gateway asks the MCP server ${key} for its tools with your own sign-in there, and you have none.`,
        [`Connect your account to the server under Tools, or with \`aigw mcp connect ${key}\`, and try again.`],
      );
    }
    return checkTools(review, server, me, now);
  }
  const result = approveTools(review, server, request.body as unknown as ToolApproval, me, now);
  if (result.approved.length) record(data, now, "mcp.tools.approve", key, { tools: result.approved.join(", ") });
  return result;
}

/** Shows what a program asks for, or takes the person's answer to it. */
function answerProgram(
  data: MockData,
  request: MockRequest,
  id: string,
  now: number,
): ClientAuthorization | ClientRedirect {
  const asked = authorizationOf(id, data.tools, data.answered);
  if (!asked) {
    throw new Failure(404, "This request ran out, or was answered already.", [
      "Go back to the program and start the sign-in again.",
    ]);
  }
  if (request.method === "GET") return asked;

  const allow = request.body.allow === true;
  if (allow && !asked.allowed) {
    throw new Failure(403, `You may not use ${asked.serverTitle}.`, ["Ask an administrator for access."]);
  }
  data.answered.add(id);
  if (allow) {
    data.clientGrants.unshift({
      id: uuid7(now, Math.random),
      user: me,
      userName: "Eva Example",
      client: asked.client ?? "",
      clientId: asked.clientId ?? "",
      server: asked.server ?? "",
      serverTitle: asked.serverTitle,
      createdAt: new Date(now).toISOString(),
      usedAt: new Date(now).toISOString(),
      expiresAt: new Date(now + (asked.hours ? asked.hours * 3_600_000 : (asked.days ?? 30) * day)).toISOString(),
    });
    record(data, now, "mcp.client.allow", me, {
      program: asked.client ?? "",
      client: asked.clientId ?? "",
      server: asked.server ?? "",
    });
  }
  // A real program listens on this computer. The mock has a page that stands for it.
  const answer = new URLSearchParams({ program: asked.client ?? "", result: allow ? "allowed" : "denied" });
  return { redirect: `/auth/mock-program?${answer}` };
}

function route(data: MockData, request: MockRequest, now: number): unknown {
  const { method, url, cookies } = request;
  const params = url.searchParams;
  const role = (["user", "viewer", "admin"] as const).find((name) => name === cookies.mock_role) ?? "admin";
  const empty = cookies.mock_empty === "1";

  if (cookies.mock_signed_out === "1") throw new Failure(401, "You aren't signed in.", ["Sign in again."]);
  // The token is fine and the account is not: every route answers this way.
  if (cookies.mock_account === "deactivated") {
    throw new Failure(
      403,
      "Your account is deactivated at the identity provider.",
      ["Ask your IT help desk to activate it again."],
      "account_deactivated",
    );
  }
  if (cookies.mock_account === "not_provisioned") {
    throw new Failure(
      403,
      "The identity provider hasn't sent your account to the gateway.",
      ["Ask an admin of the gateway to assign you to it at the identity provider."],
      "account_not_provisioned",
    );
  }
  if (cookies.mock_fail && url.pathname.startsWith(cookies.mock_fail)) {
    throw new Failure(503, "The usage database can't be reached.", [
      "Try again in a minute.",
      "If it lasts, check that Postgres is up. Requests to models still work.",
    ]);
  }
  if (cookies.mock_without && url.pathname.startsWith(cookies.mock_without)) {
    throw new Failure(404, "There is no such endpoint.", ["Check the path."]);
  }
  // A person's own sign-ins at MCP servers, and the programs they allowed, are theirs to change.
  const own = ["servers", "authorizations", "clients"].some((part) => url.pathname.startsWith(`/api/v1/mcp/${part}/`));
  if (method !== "GET") {
    if (role !== "admin" && !own) throw new Failure(403, "Only admins can change this.", ["Ask an admin."]);
    if (!request.csrf) throw new Failure(403, "The X-Aigw-Csrf header is missing.", ["Send X-Aigw-Csrf: 1."]);
  }

  const onlyMine = role === "user" || params.get("scope") === "me";
  const readAll = () => {
    if (role === "user") throw new Failure(403, "This needs the viewer or admin role.", ["Ask an admin for the role."]);
  };
  const visible = () => data.events.filter((event) => !empty && (!onlyMine || event.user === me));
  const inRange = (time: string) => {
    const [from, to] = [params.get("from"), params.get("to")];
    return (!from || Date.parse(time) >= Date.parse(from)) && (!to || Date.parse(time) < Date.parse(to));
  };

  // Whether this gateway keeps prompts and answers, and whether the caller may read them.
  const keeps = cookies.mock_content !== "off";
  // A request that a rule puts under `retention: none` is never stored. Of the rest, only an admin among the content readers may read; the person who sent a request may not read it back here either.
  const flagged = (event: UsageEvent): UsageEvent => {
    if (!keeps) return event;
    // The states a person rarely meets can be asked for: mock_content=expired, pending or lost.
    if (cookies.mock_content === "lost") return event;
    if (cookies.mock_content === "expired" || cookies.mock_content === "pending") {
      return { ...event, contentNotKept: cookies.mock_content };
    }
    if (event.retention === "none") return { ...event, contentNotKept: "policy" };
    const age = now - Date.parse(event.startedAt);
    if (age > keptHours * 3_600_000) return { ...event, contentNotKept: "expired" };
    if (age < 2 * 60_000) return { ...event, contentNotKept: "pending" };
    return { ...event, content: role === "admin" ? "readable" : "restricted" };
  };

  const path = url.pathname.split("/").slice(3).map(decodeURIComponent);
  const endpoint = `${method} ${path[0]}${path.length > 1 ? `/${["usage", "budgets", "shadow", "filter"].includes(path[0]) ? path.slice(1, 2) : "*"}` : ""}${path.length > 2 ? "/*" : ""}`;

  switch (endpoint) {
    case "GET me": {
      const groups = role === "user" ? ["engineering"] : [role, "engineering"];
      return {
        user: me,
        name: "Eva Example",
        groups,
        role,
        contentStorage: keeps ? { retentionHours: keptHours, readers: 4 } : undefined,
        support:
          params.get("mock_support") === "0"
            ? undefined
            : { name: "the platform team", url: "https://chat.example.com/ai-gateway" },
      } satisfies Me;
    }
    case "GET budgets/me":
      return budgets(data, me, now, empty);
    case "GET filter/properties":
      return { items: properties } satisfies FilterPropertyList;
    case "GET models":
      return { items: modelsFor(role, params.get("all") === "true", now) } satisfies ModelList;
    case "GET connect":
      return {
        gateway: "https://ai.example.com",
        dashboard: "https://ai.example.com",
        signIn: {
          issuer: "https://login.example.com/tenant/v2.0",
          clientId: "00000000-0000-4000-8000-0000000000c1",
          scopes: ["openid", "email", "profile", "offline_access"],
          token: "access",
        },
        formats: ["messages", "responses", "chat"],
        version: "1.4.0",
      } satisfies Discovery;

    case "GET usage/summary": {
      const terms = parseFilter(params.get("q") ?? "", now);
      const user = params.get("user");
      const events = visible().filter(
        (event) => (!user || event.user === user) && inRange(event.startedAt) && matchesEvent(terms, event),
      );
      return summarize(events, params, now);
    }
    case "GET usage/events": {
      const terms = parseFilter(params.get("q") ?? "", now);
      const limit = Math.min(1_000, Number(params.get("limit")) || pageSize);
      const cursor = Number(params.get("cursor")) || 0;
      const descending = params.get("order") === "desc";
      const ordered = descending ? visible().reverse() : visible();
      const items = ordered
        .filter((event) => inRange(event.startedAt) && matchesEvent(terms, event))
        .filter((event) => !cursor || (descending ? event.cursor < cursor : event.cursor > cursor))
        .slice(0, limit);
      return { items: items.map(flagged), nextCursor: items.at(-1)?.cursor ?? cursor } satisfies UsageEventList;
    }
    case "GET usage/events/*": {
      const event = visible().find(({ requestId }) => requestId === path[2]);
      const refusal = refusalsOf(data.users, now).find(
        ({ requestId, user }) => requestId === path[2] && (role !== "user" || user === me),
      );
      if (!event && path[3] === "decision" && refusal) return refusedDecision(refusal) satisfies Decision;
      if (!event) throw new Failure(404, "There is no such request.", ["Check the ID."]);
      if (path[3] === "decision") return decisionOf(event) satisfies Decision;
      if (path[3] !== "content") throw new Failure(404, "There is no such page.", []);
      if (!keeps) {
        throw new Failure(404, "This gateway keeps no prompts or answers.", [
          "An operator can turn that on in the configuration.",
        ]);
      }
      if (!flagged(event).content) {
        throw new Failure(404, "Nothing is stored for this request.", [
          "The gateway deletes what it kept after a while, and keeps nothing where a rule forbids it.",
        ]);
      }
      if (flagged(event).content !== "readable") {
        throw new Failure(403, "You may not read what this request carried.", [
          "Ask an admin of the gateway, who can.",
        ]);
      }
      // Reading what somebody wrote leaves a trace.
      record(data, now, "content.read", event.user, { request: event.requestId });
      return contentOf(event, cookies.mock_content) satisfies StoredContent;
    }

    case "GET sessions": {
      const terms = parseFilter(params.get("q") ?? "", now);
      const bySession = Map.groupBy(visible(), (event) => event.session);
      const matching = data.sessions.filter((session) => {
        const events = bySession.get(session.id);
        return events !== undefined && inRange(session.startedAt) && matchesSession(terms, session, events);
      });
      if (params.get("sort") === "cost") matching.sort((left, right) => right.costMicros - left.costMicros);
      // The total comes with the first page only, as the gateway does it.
      const total = params.get("page")
        ? undefined
        : {
            sessions: matching.length,
            requests: matching.reduce((sum, session) => sum + session.requests, 0),
            errors: matching.reduce((sum, session) => sum + session.errors, 0),
            costMicros: matching.reduce((sum, session) => sum + session.costMicros, 0),
          };
      return { ...page(matching, params), total } satisfies SessionList;
    }
    case "GET sessions/*": {
      const session = data.sessions.find(({ id, user }) => id === path[1] && (role !== "user" || user === me));
      if (!session) {
        throw new Failure(404, "There is no such session.", [
          "Check the link. Sessions of other people are only visible to viewers and admins.",
        ]);
      }
      return {
        ...session,
        events: data.events.filter((event) => event.session === session.id).map(flagged),
      } satisfies SessionDetail;
    }

    case "GET users": {
      readAll();
      const q = (params.get("q") ?? "").toLowerCase();
      const matching = data.users
        .filter(
          ({ id, name, userName, externalId }) =>
            !empty && `${id} ${name} ${userName ?? ""} ${externalId ?? ""}`.toLowerCase().includes(q),
        )
        .sort((left, right) => (left.name ?? "").localeCompare(right.name ?? ""));
      return page(matching, params) satisfies UserList;
    }
    case "GET users/*": {
      readAll();
      const user = data.users.find(({ id }) => id === path[1]);
      if (!user) throw new Failure(404, "There is no such user.", ["Check the ID. People appear after they sign in."]);
      return user;
    }
    case "GET users/*/*":
      readAll();
      return budgets(data, path[1], now, false);
    case "POST users/*/*": {
      const user = data.users.find(({ id }) => id === path[1]);
      if (!user) throw new Failure(404, "There is no such user.", ["Check the ID."]);
      user.blocked = true;
      user.blockReason = required(request.body.reason, "reason");
      record(data, now, "user.block", user.id, { reason: user.blockReason });
      return user;
    }
    case "DELETE users/*/*": {
      const user = data.users.find(({ id }) => id === path[1]);
      if (!user) throw new Failure(404, "There is no such user.", ["Check the ID."]);
      user.blocked = false;
      user.blockReason = undefined;
      record(data, now, "user.unblock", user.id);
      return user;
    }

    case "POST mcp/*": {
      // Cut a person off from one server, or from all of them.
      const { user, server, reason } = request.body as { user?: string; server?: string; reason?: string };
      if (!user) throw new Failure(400, 'The field "user" is missing.', ["Fill it in and send the request again."]);
      const done = disconnect(data.control, user, server);
      record(data, now, "mcp.user.disconnect", user, {
        ...(reason ? { reason } : {}),
        server: server ?? "",
        removed: done.removed.map((gone) => gone.server).join(", "),
      });
      return done satisfies ToolDisconnection;
    }
    case "PUT mcp/*/*": {
      if (role !== "admin") throw new Failure(403, "Only admins can change this.", ["Ask an admin."]);
      const { reason, disconnect: everyone } = request.body as { reason?: string; disconnect?: boolean };
      if (!reason?.trim())
        throw new Failure(400, 'The field "reason" is missing.', ["Fill it in and send the request again."]);
      const stop: ToolStop = { at: new Date(now).toISOString(), by: me, byName: "Eva Example", reason: reason.trim() };
      if (path[1] === "control") {
        data.control.off = stop;
        record(data, now, "mcp.off", "mcp", { reason: stop.reason ?? "" });
        return controlState(data.control, data.tools) satisfies ToolControl;
      }
      const server = data.tools.find((tool) => tool.key === path[2]);
      if (!server)
        throw new Failure(404, "This gateway has no MCP server of that name.", ["`aigw mcp list` shows the servers."]);
      data.control.disabled[server.key] = stop;
      let removed = 0;
      if (everyone) {
        removed = data.control.connections.filter((held) => held.server === server.key).length;
        data.control.connections = data.control.connections.filter((held) => held.server !== server.key);
      }
      record(data, now, "mcp.server.disable", server.key, {
        reason: stop.reason ?? "",
        ...(everyone ? { disconnect: "everyone" } : {}),
      });
      return controlState(data.control, data.tools, removed) satisfies ToolControl;
    }
    case "GET mcp/*": {
      if (path[1] === "clients") {
        const whose = params.get("user");
        if (role === "user" && whose && whose !== me) {
          throw new Failure(403, "You can only see the programs you allowed yourself.", ["Leave out the user."]);
        }
        const enabled = cookies.mock_without !== "client-sign-in";
        return {
          enabled,
          items: data.clientGrants.filter((grant) => enabled && !empty && grant.user === (whose ?? me)),
        } satisfies ClientGrantList;
      }
      if (path[1] === "control" || path[1] === "connections" || path[1] === "sessions") {
        readAll();
        if (path[1] === "control") return controlState(data.control, empty ? [] : data.tools) satisfies ToolControl;
        if (path[1] === "sessions") return { items: empty ? [] : data.control.sessions } satisfies ToolSessionList;
        const wanted = params.get("server");
        return {
          items: data.control.connections.filter((held) => !empty && (!wanted || held.server === wanted)),
        } satisfies PersonConnectionList;
      }
      if (path[1] !== "calls") {
        return {
          items: empty
            ? []
            : data.tools.map((tool) => ({ ...tool, off: stopFor(data.control, tool.key, role !== "user") })),
          address: empty ? undefined : data.tools[0]?.url.replace(/\/[^/]+$/, ""),
        } satisfies ToolServerList;
      }
      // A user gets their own. Viewers and admins get everybody's, or one person's.
      const whose = params.get("user");
      if (role === "user" && whose && whose !== me) {
        throw new Failure(403, "You can only see your own tool calls.", ["Leave out the user."]);
      }
      const of = role === "user" ? me : whose;
      const wanted = (name: string, value: string) => !params.get(name) || params.get(name) === value;
      return {
        items: stageCalls(now, data.users).filter(
          (call) =>
            !empty &&
            inRange(call.at) &&
            (!of || call.user === of) &&
            wanted("server", call.server) &&
            wanted("tool", call.tool) &&
            wanted("decision", call.decision),
        ),
      } satisfies ToolCallList;
    }
    case "GET mcp/*/*":
    case "POST mcp/*/*":
    case "DELETE mcp/*/*": {
      if (path[1] === "authorizations") return answerProgram(data, request, path[2], now);
      if (path[1] === "clients") {
        const grant = data.clientGrants.find(({ id, user }) => id === path[2] && (role === "admin" || user === me));
        if (!grant) throw new Failure(404, "There is no such program.", ["It may have been removed already."]);
        data.clientGrants = data.clientGrants.filter((held) => held !== grant);
        record(data, now, "mcp.client.revoke", grant.user, {
          program: grant.client,
          client: grant.clientId,
          server: grant.server,
        });
        return grant satisfies ClientGrant;
      }
      if (path[1] === "sessions") {
        const { session, reason } = request.body as { session?: string; reason?: string };
        const held = data.control.sessions.find((item) => item.session === session);
        if (!session)
          throw new Failure(400, 'The field "session" is missing.', ["Fill it in and send the request again."]);
        const ended: ToolStop = {
          at: new Date(now).toISOString(),
          by: me,
          byName: "Eva Example",
          reason: reason || undefined,
        };
        if (held) held.ended = ended;
        record(data, now, "mcp.session.end", held?.user ?? session, {
          session,
          ...(held ? { server: held.server } : {}),
          ...(reason ? { reason } : {}),
        });
        return ended satisfies ToolStop;
      }
      if (path[1] === "control" || path[3] === "disabled") {
        if (role !== "admin") throw new Failure(403, "Only admins can change this.", ["Ask an admin."]);
        if (path[1] === "control") {
          if (data.control.off) record(data, now, "mcp.on", "mcp");
          data.control.off = undefined;
        } else {
          if (data.control.disabled[path[2]]) record(data, now, "mcp.server.enable", path[2]);
          delete data.control.disabled[path[2]];
        }
        return controlState(data.control, data.tools) satisfies ToolControl;
      }
      if (path[3] !== "tools") {
        return method === "POST"
          ? (startConnection(personal(data, path[2]), cookies.mock_consent, now) satisfies ToolConnectionStart)
          : (endConnection(personal(data, path[2])) satisfies ToolConnectionEnd);
      }
      readAll();
      if (method !== "GET" && role !== "admin")
        throw new Failure(403, "Only admins can change this.", ["Ask an admin."]);
      return reviewTools(data, request, path, now);
    }

    case "GET grants":
      readAll();
      return { items: empty ? [] : data.grants } satisfies GrantList;
    case "POST grants": {
      const { user, budget, amountMicros } = request.body;
      if (typeof amountMicros !== "number" || amountMicros <= 0) {
        throw new Failure(400, "The amount has to be more than zero.", [
          "Send amountMicros in millionths of a dollar.",
        ]);
      }
      const grant: Grant = {
        id: uuid7(now, Math.random),
        user: required(user, "user"),
        budget: required(budget, "budget"),
        amountMicros,
        reason: required(request.body.reason, "reason"),
        createdBy: me,
        createdAt: new Date(now).toISOString(),
        expiresAt: new Date(now + 4 * day).toISOString(),
      };
      data.grants.unshift(grant);
      record(data, now, "grant.create", grant.user, { budget: grant.budget, reason: grant.reason });
      return grant;
    }
    case "DELETE grants/*": {
      const grant = data.grants.find(({ id }) => id === path[1]);
      data.grants = data.grants.filter(({ id }) => id !== path[1]);
      if (grant) record(data, now, "grant.delete", grant.user, { budget: grant.budget });
      return undefined;
    }

    case "GET health": {
      readAll();
      const stepSeconds = Math.max(60, Number(params.get("stepSeconds")) || 1_800);
      const from = params.get("from") ?? new Date(now - day).toISOString();
      const to = params.get("to") ?? new Date(now).toISOString();
      return healthReport(
        empty ? [] : data.events,
        empty ? [] : data.breaks,
        empty ? [] : data.refusals,
        from,
        to,
        stepSeconds,
      );
    }
    case "GET refusals": {
      // A user gets their own. Viewers and admins get everybody's, or one person's.
      const whose = params.get("user");
      if (role === "user" && whose && whose !== me) {
        throw new Failure(403, "You can only list your own refused requests.", ["Leave out the user."]);
      }
      const of = role === "user" ? me : whose;
      const items = refusalsOf(data.users, now).filter(
        (item) => !empty && inRange(item.at) && (!of || item.user === of),
      );
      return {
        items,
        notListed: items.reduce((sum, { more = 0 }) => sum + more, 0),
      } satisfies RefusedRequestList;
    }
    case "GET groups":
      readAll();
      return { items: empty ? [] : groupsOf(data).map(({ people: _, ...group }) => group) } satisfies GroupList;
    case "GET groups/*": {
      readAll();
      // The ID, the external ID or the name.
      const group = groupsOf(data).find(({ id, externalId, name }) => [id, externalId, name].includes(path[1]));
      if (!group) throw new Failure(404, "There is no such group.", ["Check the name or the ID."]);
      return group satisfies GroupDetail;
    }
    case "GET upstreams":
      readAll();
      return {
        items: empty
          ? []
          : data.upstreams.map((upstream) => ({
              ...upstream,
              mock: cookies.mock_fake === "1" && upstream.name === "foundry-decision",
            })),
      } satisfies UpstreamList;
    case "GET config": {
      readAll();
      const warnings = empty
        ? []
        : [
            "auth.viewerGroups: nobody has the group viewer. The identity provider sent no group with this name or ID, and nobody who sent a request has it as a role. Check the name, or use the ID the identity provider has for the group.",
          ];
      return { yaml: configYAML, warnings } satisfies Config;
    }
    case "GET audit":
      readAll();
      return page(empty ? [] : data.audit.map((entry) => named(data, entry)), params) satisfies AuditList;

    case "GET shadow/reports":
      readAll();
      return { items: empty ? [] : data.reports } satisfies ShadowReportList;
    case "POST shadow/runs": {
      const { tag, mode, policies, samplePercent, durationSeconds } = request.body;
      if (mode !== undefined && mode !== "replay") {
        throw new Failure(400, "The mode has to be replay.", ["Leave the mode out."]);
      }
      if ((tag === "policies") !== (policies !== undefined)) {
        throw new Failure(400, "Policies and the tag policies only work together.", [
          "Run `aigw shadow start --policies <directory>`, or choose another tag.",
        ]);
      }
      const run = {
        id: `run-${now}`,
        tag: required(tag, "tag"),
        mode: "replay",
        samplePercent: Number(samplePercent),
        startedBy: me,
        startedAt: new Date(now).toISOString(),
        endsAt: new Date(now + Number(durationSeconds) * 1_000).toISOString(),
      };
      data.reports.unshift({ run, compared: 0, identical: 0, dropped: 0, failed: 0, differences: [] });
      record(data, now, "shadow.start", run.tag, { mode: run.mode });
      return run;
    }
    case "DELETE shadow/runs/*": {
      const report = data.reports.find(({ run }) => run.id === path[2]);
      if (report) report.run.endsAt = new Date(now).toISOString();
      if (report) record(data, now, "shadow.stop", report.run.tag);
      return undefined;
    }
  }
  throw new Failure(404, "There is no such endpoint.", ["Check the path."]);
}

function page<T>(items: T[], params: URLSearchParams): { items: T[]; nextPage?: string } {
  const start = Number(params.get("page")) || 0;
  const end = start + pageSize;
  return { items: items.slice(start, end), nextPage: end < items.length ? String(end) : undefined };
}

function required(value: unknown, name: string): string {
  if (typeof value === "string" && value.trim()) return value.trim();
  throw new Failure(400, `The field "${name}" is missing.`, ["Fill it in and send the request again."]);
}

/** Adds the display names, the way the gateway looks them up when it answers. */
function named(data: MockData, entry: AuditEntry): AuditEntry {
  const nameOf = (id: string) => data.users.find((user) => user.id === id)?.name;
  return { ...entry, actorName: nameOf(entry.actor), targetName: nameOf(entry.target) };
}

function record(data: MockData, now: number, action: string, target: string, details?: Record<string, string>): void {
  data.audit.unshift({ at: new Date(now).toISOString(), actor: me, action, target, details });
}

function dimensions(event: UsageEvent, name: string): string[] {
  switch (name) {
    case "day":
      return [event.startedAt.slice(0, 10)];
    case "hour":
      return [`${event.startedAt.slice(0, 13)}:00:00Z`];
    case "group":
      return event.groups?.length ? event.groups : [""];
    case "model":
    case "upstream":
    case "client":
    case "session":
    case "user":
      return [event[name] ?? ""];
    default:
      throw new Failure(400, `Usage can't be grouped by "${name}".`, [
        "Use user, group, model, upstream, client, session, day or hour.",
      ]);
  }
}

function summarize(events: UsageEvent[], params: URLSearchParams, now: number): UsageSummary {
  const groupBy = (params.get("groupBy") ?? "model").split(",");
  const rows = new Map<string, UsageSummaryRow>();
  for (const event of events) {
    let keys: Record<string, string>[] = [{}];
    for (const name of groupBy) {
      keys = keys.flatMap((key) => dimensions(event, name).map((value) => ({ ...key, [name]: value })));
    }
    for (const key of keys) {
      const id = JSON.stringify(key);
      let row = rows.get(id);
      if (!row) {
        if (key.user && event.userName) key.userName = event.userName;
        row = {
          key,
          requests: 0,
          errors: 0,
          upstreamErrors: 0,
          failovers: 0,
          usage: emptyUsage(),
          costMicros: 0,
          durationMillis: 0,
          firstByteMillis: 0,
        };
        rows.set(id, row);
      }
      row.requests++;
      if (event.status >= 400) row.errors++;
      if (event.status >= 400 && event.error?.startsWith("upstream_")) row.upstreamErrors++;
      if (new Set(event.tried?.map(({ upstream }) => upstream)).size > 1) row.failovers++;
      row.costMicros += event.costMicros;
      row.durationMillis += event.durationMillis;
      row.firstByteMillis += event.firstByteMillis;
      for (const field of Object.keys(row.usage) as (keyof typeof row.usage)[]) row.usage[field] += event.usage[field];
    }
  }
  const items = [...rows.values()].sort((left, right) => right.costMicros - left.costMicros);
  const time = groupBy[0];
  if (time === "day" || time === "hour") items.sort((left, right) => left.key[time].localeCompare(right.key[time]));
  const kept = keepTop(items, groupBy, Number(params.get("top")) || 0);
  return {
    from: params.get("from") ?? new Date(now - 30 * day).toISOString(),
    to: params.get("to") ?? new Date(now).toISOString(),
    groupBy,
    ...kept,
  };
}

/**
 * `top=N` as the gateway does it: the rows of the N most expensive values of
 * the first dimension stay, and the rest is added up in rows whose key for
 * that dimension is empty.
 */
function keepTop(
  items: UsageSummaryRow[],
  groupBy: string[],
  top: number,
): { items: UsageSummaryRow[]; others?: number } {
  const [first, ...further] = groupBy;
  const sizes = new Map<string, number>();
  for (const row of items) sizes.set(row.key[first], (sizes.get(row.key[first]) ?? 0) + row.costMicros);
  if (top <= 0 || sizes.size <= top) return { items };
  const ranked = [...sizes].sort((left, right) => right[1] - left[1]).map(([value]) => value);
  const largest = new Set(ranked.slice(0, top));
  const result: UsageSummaryRow[] = [];
  const rest = new Map<string, UsageSummaryRow>();
  for (const row of items) {
    if (largest.has(row.key[first])) {
      result.push(row);
      continue;
    }
    const id = further.map((name) => row.key[name]).join("\u0000");
    let sum = rest.get(id);
    if (!sum) {
      sum = { ...row, key: { ...row.key, [first]: "" }, usage: { ...row.usage } };
      rest.set(id, sum);
      result.push(sum);
      continue;
    }
    for (const field of [
      "requests",
      "errors",
      "upstreamErrors",
      "failovers",
      "costMicros",
      "durationMillis",
      "firstByteMillis",
    ] as const) {
      sum[field] += row[field];
    }
    for (const field of Object.keys(sum.usage) as (keyof typeof sum.usage)[]) sum.usage[field] += row.usage[field];
  }
  return { items: result, others: ranked.length - top };
}

function budgets(data: MockData, user: string, now: number, empty: boolean): BudgetList {
  if (empty) return { user, items: [] };
  const spent = (since: number, model = "") =>
    data.events
      .filter((event) => event.user === user && Date.parse(event.startedAt) >= since && event.model.includes(model))
      .reduce((sum, event) => sum + event.costMicros, 0);
  const granted = (budget: string) =>
    data.grants
      .filter((grant) => grant.user === user && grant.budget === budget)
      .reduce((sum, { amountMicros }) => sum + amountMicros, 0);

  const midnight = Math.floor(now / day) * day;
  const weekStart = midnight - ((new Date(now).getUTCDay() + 6) % 7) * day;
  const weekEnd = new Date(weekStart + 7 * day).toISOString();
  const sessionSpend = spent(now - 2 * 3_600_000);
  const items: Budget[] = [
    {
      name: "session",
      spentMicros: sessionSpend,
      limitMicros: 25_000_000 + granted("session"),
      grantedMicros: granted("session") || undefined,
      startedAt: sessionSpend ? new Date(now - 1.8 * 3_600_000).toISOString() : undefined,
      resetsAt: sessionSpend ? new Date(now + 3.2 * 3_600_000).toISOString() : undefined,
    },
    {
      name: "weekly",
      spentMicros: spent(weekStart),
      limitMicros: 150_000_000 + granted("weekly"),
      grantedMicros: granted("weekly") || undefined,
      startedAt: new Date(weekStart).toISOString(),
      resetsAt: weekEnd,
    },
    {
      name: "fable-weekly",
      models: ["claude-fable-*"],
      spentMicros: user === me ? 40_120_000 : spent(weekStart, "fable"),
      limitMicros: 40_000_000 + granted("fable-weekly"),
      grantedMicros: granted("fable-weekly") || undefined,
      startedAt: new Date(weekStart).toISOString(),
      resetsAt: weekEnd,
    },
  ];
  return { user, items };
}
