// The search speaks filt-rs: `model contains "opus" && cost > 1 && error`.
// The server parses and runs a filter. This file only splits one into words,
// for the completion and for building links.

export type TokenKind = "name" | "string" | "number" | "duration" | "operator" | "open" | "close" | "comma" | "unknown";

export interface Token {
  kind: TokenKind;
  text: string;
  start: number;
  end: number;
  /** False for a string whose closing quote is still missing. */
  closed?: boolean;
}

/** Operators that are written as words. */
export const wordOperators = [
  "contains",
  "contains_cs",
  "in",
  "in_cs",
  "startswith",
  "startswith_cs",
  "endswith",
  "endswith_cs",
  "like",
  "like_cs",
  "matches",
] as const;

const symbols = ["==", "!=", ">=", "<=", "&&", "||", ">", "<", "!", "+", "-"];

export function tokenize(text: string): Token[] {
  const tokens: Token[] = [];
  let at = 0;
  while (at < text.length) {
    const start = at;
    const char = text[at];
    if (/\s/.test(char)) {
      at++;
      continue;
    }
    if (char === '"') {
      at++;
      while (at < text.length && text[at] !== '"') at += text[at] === "\\" ? 2 : 1;
      const closed = at < text.length;
      at = Math.min(text.length, at + 1);
      tokens.push({ kind: "string", text: text.slice(start, at), start, end: at, closed });
      continue;
    }
    const word = /^[A-Za-z_][\w.]*/.exec(text.slice(at))?.[0];
    if (word) {
      at += word.length;
      const operator = (wordOperators as readonly string[]).includes(word.toLowerCase());
      tokens.push({ kind: operator ? "operator" : "name", text: word, start, end: at });
      continue;
    }
    const number = /^\d+(\.\d+)?[A-Za-z\d.]*/.exec(text.slice(at))?.[0];
    if (number) {
      at += number.length;
      tokens.push({ kind: /[A-Za-z]/.test(number) ? "duration" : "number", text: number, start, end: at });
      continue;
    }
    const symbol = symbols.find((candidate) => text.startsWith(candidate, at));
    if (symbol) {
      at += symbol.length;
      tokens.push({ kind: "operator", text: symbol, start, end: at });
      continue;
    }
    at++;
    const kind =
      char === "(" || char === "["
        ? "open"
        : char === ")" || char === "]"
          ? "close"
          : char === ","
            ? "comma"
            : "unknown";
    tokens.push({ kind, text: char, start, end: at });
  }
  return tokens;
}

/** Writes text as a string of the filter language. */
export function quote(value: string): string {
  return `"${value.replace(/[\\"]/g, "\\$&")}"`;
}

/** Reads a string of the filter language. */
export function unquote(literal: string): string {
  return literal.replace(/^"|"$/g, "").replace(/\\(.)/g, "$1");
}

/** Both filters have to match. Empty ones are left out. */
export function both(...filters: string[]): string {
  const present = filters.map((filter) => filter.trim()).filter(Boolean);
  if (present.length < 2) return present[0] ?? "";
  return present
    .map((filter) => (tokenize(filter).some(({ text }) => text === "||") ? `(${filter})` : filter))
    .join(" && ");
}

/** The property has exactly this value. */
export function equals(property: string, value: string): string {
  return property === "groups" ? `${quote(value)} in groups` : `${property} == ${quote(value)}`;
}

/** Requests that started on this UTC day or later. */
export function since(day: string): string {
  return `started >= datetime(${quote(day)})`;
}

/** Requests that started at `from` or later and before `to`, both as ISO times. */
export function during(from: string, to: string): string {
  return `started >= datetime(${quote(from)}) && started < datetime(${quote(to)})`;
}
