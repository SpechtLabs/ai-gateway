// The filter language. web/README.md describes it for people, and
// testdata/query-cases.json pins it for this parser and the server's.

export const stringFields = ["model", "upstream", "client", "user", "group", "session"] as const;
export const fields = [...stringFields, "status", "cost", "duration", "after", "before"] as const;

export type StringField = (typeof stringFields)[number];
export type Field = (typeof fields)[number];
export type Operator = ">" | "<" | ">=" | "<=";

/** One condition. A match has to satisfy all of them. */
export type Term =
  | { field: "text"; value: string }
  | { field: StringField; any: string[] }
  | { field: "status"; any: ("error" | "ok" | number)[] }
  /** The value is in millionths of a dollar. */
  | { field: "cost"; op: Operator; value: number }
  /** The value is in milliseconds. */
  | { field: "duration"; op: Operator; value: number }
  /** The value is an RFC 3339 time in UTC. */
  | { field: "after" | "before"; value: string };

export interface QueryError {
  /** Where the faulty part starts and ends in the query. */
  start: number;
  end: number;
  message: string;
}

export interface Query {
  terms: Term[];
  errors: QueryError[];
}

/** A part of the query between spaces, with its quotes resolved. */
export interface Token {
  start: number;
  end: number;
  /** Set when there is a colon outside quotes. */
  name?: string;
  /** The text, or the values between the commas. */
  values: string[];
  /** Where the last value starts, for completion. */
  lastValueStart: number;
  unterminated: boolean;
}

export function tokenize(query: string): Token[] {
  const tokens: Token[] = [];
  let index = 0;

  while (index < query.length) {
    if (/\s/.test(query[index])) {
      index++;
      continue;
    }

    const token: Token = { start: index, end: index, values: [], lastValueStart: index, unterminated: false };
    let current = "";
    let quoted = false;

    for (; index < query.length; index++) {
      const char = query[index];
      if (quoted) {
        if (char === "\\" && (query[index + 1] === '"' || query[index + 1] === "\\")) {
          current += query[++index];
        } else if (char === '"') {
          quoted = false;
        } else {
          current += char;
        }
      } else if (char === '"') {
        quoted = true;
      } else if (/\s/.test(char)) {
        break;
      } else if (char === ":" && token.name === undefined) {
        token.name = current.toLowerCase();
        token.lastValueStart = index + 1;
        current = "";
      } else if (char === "," && token.name !== undefined) {
        token.values.push(current);
        token.lastValueStart = index + 1;
        current = "";
      } else {
        current += char;
      }
    }

    token.values.push(current);
    token.end = index;
    token.unterminated = quoted;
    tokens.push(token);
  }

  return tokens;
}

export function parseQuery(query: string): Query {
  const result: Query = { terms: [], errors: [] };

  for (const token of tokenize(query)) {
    const parsed = parseToken(token);
    if (typeof parsed === "string") {
      result.errors.push({ start: token.start, end: token.end, message: parsed });
    } else {
      result.terms.push(parsed);
    }
  }

  return result;
}

/** Returns the term, or what is wrong with it. */
function parseToken(token: Token): Term | string {
  if (token.unterminated) return 'The closing " is missing.';

  const { name, values } = token;
  if (name === undefined) {
    return values[0] === "" ? "The quotes are empty." : { field: "text", value: values[0] };
  }
  if (!isField(name)) {
    return `There is no filter "${name}". Put the text in quotes to search for it as it is.`;
  }
  if (values.includes("")) return `${name}: needs a value.`;

  if (name === "status") return parseStatus(values);
  if (isStringField(name)) return { field: name, any: values };
  if (values.length > 1) return `${name}: takes one value.`;
  if (name === "cost") return parseCost(values[0]);
  if (name === "duration") return parseDuration(values[0]);
  return parseTime(name, values[0]);
}

export function isField(name: string): name is Field {
  return (fields as readonly string[]).includes(name);
}

function isStringField(name: string): name is StringField {
  return (stringFields as readonly string[]).includes(name);
}

function parseStatus(values: string[]): Term | string {
  const any: ("error" | "ok" | number)[] = [];
  for (const value of values.map((raw) => raw.toLowerCase())) {
    if (value === "error" || value === "ok") any.push(value);
    else if (/^[1-5]\d\d$/.test(value)) any.push(Number(value));
    else return "status: takes error, ok or a number such as 429.";
  }
  return { field: "status", any };
}

const comparison = /^(>=|<=|>|<)(.+)$/;

function parseCost(value: string): Term | string {
  const [, op, amount] = comparison.exec(value) ?? [];
  const micros = amount === undefined ? undefined : dollarsToMicros(amount);
  if (micros === undefined) return "cost: takes a comparison in dollars, such as >1 or <=0.25.";
  return { field: "cost", op: op as Operator, value: micros };
}

/** Reads dollars with up to six decimals, without rounding errors. */
export function dollarsToMicros(text: string): number | undefined {
  const [, whole, fraction = ""] = /^\$?(\d{1,9})(?:\.(\d{1,6}))?$/.exec(text.trim()) ?? [];
  if (whole === undefined) return undefined;
  return Number(whole) * 1_000_000 + Number(fraction.padEnd(6, "0"));
}

const unitMillis: Record<string, number> = { ms: 1, s: 1_000, m: 60_000, h: 3_600_000 };

function parseDuration(value: string): Term | string {
  const problem = "duration: takes a comparison with a unit, such as >30s, <500ms or >=1h30m.";
  const [, op, amount] = comparison.exec(value) ?? [];
  if (amount === undefined || !/^(\d{1,9}(\.\d{1,3})?(ms|s|m|h))+$/.test(amount)) return problem;

  let total = 0;
  for (const [, number, unit] of amount.matchAll(/([\d.]+)(ms|s|m|h)/g)) {
    if (unit === "ms" && number.includes(".")) return problem;
    total += Math.round(Number(number) * unitMillis[unit]);
  }
  return { field: "duration", op: op as Operator, value: total };
}

function parseTime(field: "after" | "before", value: string): Term | string {
  const problem = `${field}: takes a date such as 2026-12-01, or a time such as 2026-12-01T09:30:00Z.`;
  const [, date, time] = /^(\d{4}-\d\d-\d\d)(T\d\d:\d\d:\d\d(?:\.\d{1,3})?(?:Z|[+-]\d\d:\d\d))?$/i.exec(value) ?? [];
  if (date === undefined) return problem;

  // Date accepts 2026-02-30 and moves it into March, so compare.
  const midnight = new Date(`${date}T00:00:00Z`);
  if (Number.isNaN(midnight.getTime()) || midnight.toISOString().slice(0, 10) !== date) return problem;

  const instant = time ? new Date(value.toUpperCase()) : midnight;
  if (Number.isNaN(instant.getTime())) return problem;
  return { field, value: instant.toISOString() };
}

/** Writes a value so that the parser reads exactly this value. */
export function quote(value: string): string {
  return /[\s",:\\]/.test(value) ? `"${value.replace(/[\\"]/g, "\\$&")}"` : value;
}

/** Returns the query with one filter replaced, or removed when there is no value. */
export function withFilter(query: string, field: Field, value?: string): string {
  const kept = tokenize(query)
    .filter((token) => token.name !== field)
    .map((token) => query.slice(token.start, token.end));
  if (value) kept.push(`${field}:${quote(value)}`);
  return kept.join(" ");
}
