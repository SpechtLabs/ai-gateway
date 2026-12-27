// Runs filt-rs filters for the mock API, so that the UI can be developed
// without the gateway. The real parser is filt-rs in the server. The cases in
// pkg/store/postgres/testdata/search-cases.json hold both to the same answers.
import type { FilterProperty, Session, UsageEvent } from "../src/lib/api/types.gen.ts";
import { type Token, tokenize, unquote } from "../src/lib/filter/language.ts";

/** Milliseconds, kept apart from plain numbers. */
interface Span {
  millis: number;
}

type Value = null | boolean | number | string | Span | Date | Value[];
type Scope = Record<string, Value>;
type Node = (scope: Scope) => Value;
/** The names that hold an ID: `user` and `session`. */
const ids = new WeakSet<Node>();

export class FilterError extends Error {}

/** What a filter can name. The server serves the same list. */
export const properties: FilterProperty[] = [
  { name: "model", kind: "text", description: "The model that answered", example: 'model contains "opus"' },
  {
    name: "requested_model",
    kind: "text",
    description: "The name the client sent, such as an alias",
    example: 'requested_model == "sonnet"',
  },
  { name: "upstream", kind: "text", description: "The provider that ran it", example: 'upstream == "bedrock"' },
  {
    name: "client",
    kind: "text",
    description: "The program that sent it",
    example: 'client in ["codex", "claude-code"]',
  },
  {
    name: "client_version",
    kind: "text",
    description: "The version of that program",
    example: 'client_version startswith "2.1"',
  },
  { name: "user", kind: "text", description: "The ID of the person", example: 'user == "entra:1f0c"' },
  {
    name: "user_name",
    kind: "text",
    description: "The sign-in name of the person",
    example: 'user_name contains "eva"',
  },
  { name: "groups", kind: "list", description: "The groups of the person", example: '"engineering" in groups' },
  { name: "session", kind: "text", description: "The ID of the conversation", example: 'session startswith "0199"' },
  {
    name: "request",
    kind: "text",
    description: "The ID of the request",
    example: 'request == "019b76da-a800-79dd-84e4-61268c8034f5"',
  },
  {
    name: "endpoint",
    kind: "text",
    description: "The path the program called, such as /v1/messages",
    example: 'endpoint == "/v1/responses"',
  },
  { name: "status", kind: "number", description: "The HTTP status of the answer", example: "status == 429" },
  { name: "error", kind: "bool", description: "Whether the request failed", example: 'error && upstream == "foundry"' },
  {
    name: "error_code",
    kind: "text",
    description: "The short code of a failure",
    example: 'error_code == "upstream_timeout"',
  },
  {
    name: "side",
    kind: "text",
    description: "Whose failure it was: provider, gateway, rule or request",
    example: 'side == "provider"',
  },
  { name: "attempts", kind: "number", description: "How many calls to providers it took", example: "attempts > 1" },
  { name: "tried", kind: "list", description: "The providers that were called", example: '"bedrock" in tried' },
  { name: "tags", kind: "list", description: "The tags the program put on the request", example: '"ci" in tags' },
  { name: "cost", kind: "number", description: "The cost of the request in US dollars", example: "cost > 0.5" },
  { name: "duration", kind: "duration", description: "How long the request took", example: "duration > 2m" },
  {
    name: "first_byte",
    kind: "duration",
    description: "How long the provider took to start answering",
    example: "first_byte > 10s",
  },
  { name: "started", kind: "time", description: "When the request started", example: "started > ago(1h)" },
  {
    name: "input",
    kind: "number",
    description: "Input tokens that were not read from the cache",
    example: "input > 100000",
  },
  { name: "output", kind: "number", description: "Output tokens", example: "output > 8000" },
  { name: "cache_read", kind: "number", description: "Input tokens read from the cache", example: "cache_read == 0" },
  {
    name: "cache_write",
    kind: "number",
    description: "Input tokens written to the cache",
    example: "cache_write > 50000",
  },
  { name: "searches", kind: "number", description: "Web searches of the request", example: "searches > 0" },
  {
    name: "session.cost",
    kind: "number",
    description: "The cost of the whole conversation",
    example: "session.cost > 5",
  },
  {
    name: "session.duration",
    kind: "duration",
    description: "From its first to its last request",
    example: "session.duration > 1h",
  },
  {
    name: "session.requests",
    kind: "number",
    description: "The requests of the conversation",
    example: "session.requests > 100",
  },
  { name: "session.errors", kind: "number", description: "Its failed requests", example: "session.errors > 0" },
  {
    name: "session.started",
    kind: "time",
    description: "When the conversation started",
    example: "session.started > ago(24h)",
  },
];

const sessionOnly = new Set(["session", "user", "user_name", "client"]);

export interface Filter {
  uses: Set<string>;
  test: (scope: Scope) => boolean;
}

/** Parses a filter. Throws a FilterError that says what is wrong. */
export function parseFilter(text: string, now: number): Filter | undefined {
  if (!text.trim()) return undefined;
  const parser = new Parser(tokenize(text), now);
  const root = parser.expression(0);
  if (parser.peek()) throw new FilterError(`Your filter contained an unexpected '${parser.peek()?.text}'.`);
  return { uses: parser.uses, test: (scope) => truthy(root(scope)) };
}

export function matchesEvent(filter: Filter | undefined, event: UsageEvent): boolean {
  if (!filter) return true;
  for (const name of filter.uses) {
    if (name.startsWith("session.")) throw new FilterError(`\`${name}\` only works in the list of sessions.`);
  }
  return filter.test(eventScope(event));
}

/**
 * A session matches by its totals. A filter that names something of a single
 * request matches when one request of the session satisfies all of it.
 */
export function matchesSession(filter: Filter | undefined, session: Session, events: UsageEvent[]): boolean {
  if (!filter) return true;
  const totals = sessionScope(session);
  if ([...filter.uses].every((name) => name.startsWith("session.") || sessionOnly.has(name)))
    return filter.test(totals);
  return events.some((event) => filter.test({ ...totals, ...eventScope(event) }));
}

function eventScope(event: UsageEvent): Scope {
  const { usage } = event;
  return {
    model: event.model,
    requested_model: event.requestedModel,
    upstream: event.upstream,
    client: event.client ?? "",
    client_version: event.clientVersion ?? "",
    user: event.user,
    user_name: event.userName ?? "",
    groups: event.groups ?? [],
    session: event.session ?? "",
    request: event.requestId,
    endpoint: event.endpoint ?? "",
    status: event.status,
    error: event.status >= 400,
    attempts: event.attempts ?? 1,
    side: event.side ?? "",
    error_code: event.error ?? "",
    tried: event.tried?.map(({ upstream }) => upstream) ?? [],
    tags: event.tags ?? [],
    cost: event.costMicros / 1_000_000,
    duration: { millis: event.durationMillis },
    first_byte: { millis: event.firstByteMillis ?? 0 },
    started: new Date(event.startedAt),
    input: usage?.input ?? 0,
    output: usage?.output ?? 0,
    cache_read: usage?.cacheRead ?? 0,
    cache_write: (usage?.cacheWrite ?? 0) + (usage?.cacheWrite1h ?? 0),
    searches: 0,
  };
}

function sessionScope(session: Session): Scope {
  return {
    session: session.id,
    user: session.user,
    user_name: session.userName ?? "",
    client: session.client ?? "",
    "session.cost": session.costMicros / 1_000_000,
    "session.duration": { millis: Date.parse(session.endedAt) - Date.parse(session.startedAt) },
    "session.requests": session.requests,
    "session.errors": session.errors,
    "session.started": new Date(session.startedAt),
  };
}

// How tightly an operator binds.
const levels: Record<string, number> = { "||": 1, "&&": 2, "+": 4, "-": 4 };
const comparing = 3;

class Parser {
  readonly uses = new Set<string>();
  private at = 0;
  private readonly tokens: Token[];
  private readonly now: number;

  constructor(tokens: Token[], now: number) {
    this.tokens = tokens;
    this.now = now;
  }

  peek(): Token | undefined {
    return this.tokens[this.at];
  }

  private next(): Token {
    const token = this.tokens[this.at++];
    if (!token) throw new FilterError("We reached the end of your filter while waiting for a value.");
    return token;
  }

  private expect(text: string): void {
    if (this.next().text !== text) throw new FilterError(`Your filter is missing a '${text}'.`);
  }

  expression(least: number): Node {
    let left = this.unary();
    for (;;) {
      const token = this.peek();
      if (token?.kind !== "operator" || token.text === "!") return left;
      const operator = token.text.toLowerCase();
      const level = levels[operator] ?? comparing;
      if (level <= least) return left;
      this.at++;
      left = binary(operator, left, this.expression(level));
    }
  }

  private unary(): Node {
    if (this.peek()?.text !== "!") return this.primary();
    this.at++;
    const operand = this.unary();
    return (scope) => !truthy(operand(scope));
  }

  private primary(): Node {
    const token = this.next();
    switch (token.kind) {
      case "string": {
        if (!token.closed) throw new FilterError("Your filter has a string without its closing quote.");
        const text = unquote(token.text);
        return () => text;
      }
      case "number":
        return () => Number(token.text);
      case "duration": {
        const millis = spanOf(token.text);
        return () => ({ millis });
      }
      case "name":
        return this.named(token.text);
      case "open":
        return token.text === "(" ? this.group() : this.list();
      default:
        throw new FilterError(`Your filter contained an unexpected '${token.text}'.`);
    }
  }

  private group(): Node {
    const inner = this.expression(0);
    this.expect(")");
    return inner;
  }

  private list(end = "]"): Node {
    const items: Node[] = [];
    while (this.peek() && this.peek()?.text !== end) {
      items.push(this.expression(0));
      if (this.peek()?.kind === "comma") this.at++;
    }
    this.expect(end);
    return (scope) => items.map((item) => item(scope));
  }

  private named(name: string): Node {
    if (name === "true" || name === "false") return () => name === "true";
    if (name === "null") return () => null;
    if (this.peek()?.text === "(") {
      this.at++;
      return call(name, this.list(")"), this.now);
    }
    if (!properties.some((property) => property.name === name)) {
      throw new FilterError(`There is no property \`${name}\`.`);
    }
    this.uses.add(name);
    const node: Node = (scope) => scope[name] ?? null;
    if (name === "user" || name === "session") ids.add(node);
    return node;
  }
}

const units: Record<string, number> = { ms: 1, s: 1_000, m: 60_000, h: 3_600_000, d: 86_400_000, w: 604_800_000 };

function spanOf(text: string): number {
  if (!/^(\d+(\.\d+)?(ms|s|m|h|d|w))+$/.test(text)) throw new FilterError(`'${text}' is not a duration.`);
  let total = 0;
  for (const [, amount, unit] of text.matchAll(/([\d.]+)(ms|s|m|h|d|w)/g)) total += Number(amount) * units[unit];
  return total;
}

function call(name: string, list: Node, now: number): Node {
  return (scope) => {
    const [first] = list(scope) as Value[];
    if (name === "now") return new Date(now);
    if (name === "ago" && isSpan(first)) return new Date(now - first.millis);
    if (name === "trim" && typeof first === "string") return first.trim();
    if (name === "datetime" && typeof first === "string" && !Number.isNaN(Date.parse(first))) {
      return new Date(first.includes("T") ? first : `${first}T00:00:00Z`);
    }
    throw new FilterError(`\`${name}(...)\` can't be used like this here.`);
  };
}

function binary(operator: string, left: Node, right: Node): Node {
  const exact = operator.endsWith("_cs");
  const fold = (value: Value) => (typeof value === "string" && !exact ? value.toLowerCase() : value);
  // IDs have to hit an index in the gateway, so `==` and `!=` compare them as they are written.
  const id = ids.has(left) || ids.has(right);
  const whole = (value: Value) => (id ? value : fold(value));
  switch (operator.replace(/_cs$/, "")) {
    case "&&":
      return (scope) => truthy(left(scope)) && truthy(right(scope));
    case "||":
      return (scope) => truthy(left(scope)) || truthy(right(scope));
    case "==":
      return (scope) => same(whole(left(scope)), whole(right(scope)));
    case "!=":
      return (scope) => !same(whole(left(scope)), whole(right(scope)));
    case ">":
      return (scope) => order(left(scope), right(scope)) > 0;
    case "<":
      return (scope) => order(left(scope), right(scope)) < 0;
    case ">=":
      return (scope) => order(left(scope), right(scope)) >= 0;
    case "<=":
      return (scope) => order(left(scope), right(scope)) <= 0;
    case "contains":
      return (scope) => holds(left(scope), right(scope), fold);
    case "in":
      return (scope) => holds(right(scope), left(scope), fold);
    case "startswith":
      return (scope) => String(fold(left(scope))).startsWith(String(fold(right(scope))));
    case "endswith":
      return (scope) => String(fold(left(scope))).endsWith(String(fold(right(scope))));
    case "like":
      return (scope) => glob(String(right(scope)), exact).test(String(left(scope)));
    case "+":
    case "-":
      return (scope) => add(left(scope), right(scope), operator === "+" ? 1 : -1);
    default:
      throw new FilterError(`The operator \`${operator}\` isn't available here.`);
  }
}

function isSpan(value: Value): value is Span {
  return typeof value === "object" && value !== null && "millis" in value;
}

function amount(value: Value): number {
  if (value instanceof Date) return value.getTime();
  if (isSpan(value)) return value.millis;
  return typeof value === "number" ? value : Number.NaN;
}

function truthy(value: Value): boolean {
  if (Array.isArray(value)) return value.length > 0;
  if (isSpan(value)) return value.millis !== 0;
  return Boolean(value);
}

/** Empty text and an empty list count as null, as in the server. */
function same(left: Value, right: Value): boolean {
  const blank = (value: Value) => value === null || value === "" || (Array.isArray(value) && value.length === 0);
  if (left === null || right === null) return blank(left) && blank(right);
  if (typeof left === "string" || typeof left === "boolean") return left === right;
  return amount(left) === amount(right);
}

function order(left: Value, right: Value): number {
  const difference = amount(left) - amount(right);
  // Not a number never compares, whichever way the question is put.
  return Number.isNaN(difference) ? Number.NaN : difference;
}

function holds(haystack: Value, needle: Value, fold: (value: Value) => Value): boolean {
  if (Array.isArray(haystack)) return haystack.some((item) => same(fold(item), fold(needle)));
  return (
    typeof haystack === "string" && typeof needle === "string" && String(fold(haystack)).includes(String(fold(needle)))
  );
}

function glob(pattern: string, exact: boolean): RegExp {
  const source = pattern
    .replace(/[.+^${}()|[\]\\]/g, "\\$&")
    .replace(/\*/g, ".*")
    .replace(/\?/g, ".");
  return new RegExp(`^${source}$`, exact ? "s" : "is");
}

function add(left: Value, right: Value, sign: 1 | -1): Value {
  if (left instanceof Date && isSpan(right)) return new Date(left.getTime() + sign * right.millis);
  if (isSpan(left) && isSpan(right)) return { millis: left.millis + sign * right.millis };
  return amount(left) + sign * amount(right);
}
