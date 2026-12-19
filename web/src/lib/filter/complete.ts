import type { FilterProperty } from "../api/types.gen.ts";
import { quote, type Token, tokenize, unquote } from "./language.ts";

export interface Suggestion {
  /** Replaces the text between `from` and `to`. */
  insert: string;
  label: string;
  detail?: string;
  /** Shown as a small tag, such as the type of a property. */
  tag?: string;
  /** Whether the filter is worth running after this. */
  done?: boolean;
}

export interface Completion {
  from: number;
  to: number;
  title: string;
  items: Suggestion[];
}

/** Values the page knows, by property. */
export type KnownValues = Record<string, readonly string[]>;

interface Operator {
  text: string;
  detail: string;
}

const equality: Operator[] = [
  { text: "==", detail: "is exactly" },
  { text: "!=", detail: "is not" },
];

const operators: Record<string, Operator[]> = {
  text: [
    ...equality,
    { text: "contains", detail: "has this text in it" },
    { text: "startswith", detail: "begins with" },
    { text: "endswith", detail: "ends with" },
    { text: "like", detail: "matches a pattern, * is any text" },
    { text: "in", detail: "is one of a list" },
  ],
  number: [
    { text: ">", detail: "more than" },
    { text: "<", detail: "less than" },
    { text: ">=", detail: "at least" },
    { text: "<=", detail: "at most" },
    ...equality,
    { text: "in", detail: "is one of a list" },
  ],
  duration: [
    { text: ">", detail: "longer than" },
    { text: "<", detail: "shorter than" },
    { text: ">=", detail: "at least" },
    { text: "<=", detail: "at most" },
  ],
  time: [
    { text: ">", detail: "after" },
    { text: "<", detail: "before" },
    { text: ">=", detail: "at or after" },
    { text: "<=", detail: "at or before" },
  ],
  list: [{ text: "contains", detail: "has this entry" }, ...equality],
  bool: [],
};

const joiners: Suggestion[] = [
  { insert: "&& ", label: "&&", detail: "and" },
  { insert: "|| ", label: "||", detail: "or" },
];

const examples: Record<string, readonly string[]> = {
  status: ["200", "400", "403", "429", "500", "529"],
  cost: ["0.1", "1", "10"],
  "session.cost": ["1", "5", "25"],
  number: ["0", "1", "10", "100"],
  duration: ["1s", "10s", "1m", "5m", "1h"],
  time: ["ago(1h)", "ago(1d)", "ago(7d)"],
};

const limit = 8;

/** Suggests how to continue the filter at the caret. */
export function complete(
  text: string,
  caret: number,
  properties: readonly FilterProperty[],
  known: KnownValues = {},
): Completion {
  const before = tokenize(text.slice(0, caret));
  const last = before.at(-1);
  // The word the caret is in or right behind.
  const typing = last && last.end === caret && (last.kind !== "string" || !last.closed) ? last : undefined;
  const earlier = typing ? before.slice(0, -1) : before;
  const previous = earlier.at(-1);
  const from = typing?.start ?? caret;
  const to = typing ? endOfWord(text, typing, caret) : caret;
  const typed = typing ? (typing.kind === "string" ? unquote(typing.text) : typing.text).toLowerCase() : "";
  const kindOf = (name?: string) => properties.find((property) => property.name === name)?.kind;

  // After a property or a value comes an operator, or the next condition.
  if (previous && isOperand(previous) && typing?.kind !== "string") {
    const subject = previous.kind === "name" ? kindOf(previous.text) : undefined;
    const fitting = (subject ? operators[subject] : []).map(
      ({ text: operator, detail }): Suggestion => ({ insert: `${operator} `, label: operator, detail }),
    );
    const complete = previous.kind !== "name" || subject === "bool";
    const items = [...fitting, ...(complete || !subject ? joiners : [])];
    return { from, to, title: "Operators", items: items.filter(({ label }) => label.startsWith(typed)) };
  }

  // After a comparison comes a value.
  const subject = previous?.kind === "operator" ? subjectOf(earlier) : undefined;
  if (subject && !isJoiner(previous)) {
    const kind = kindOf(subject) ?? "text";
    const textual = kind === "text" || kind === "list";
    const values = known[subject] ?? examples[subject] ?? examples[kind] ?? [];
    const items = values
      .filter((value) => value.toLowerCase().includes(typed) && value.toLowerCase() !== typed)
      .slice(0, limit)
      .map((value): Suggestion => ({ insert: `${textual ? quote(value) : value} `, label: value, done: true }));
    if (textual || typing?.kind !== "name") return { from, to, title: `Values of ${subject}`, items };
  }

  // Otherwise a condition starts here.
  const items = properties
    .filter(({ name }) => name.startsWith(typed) || (typed.length > 1 && name.includes(typed)))
    .map(
      ({ name, kind, description }): Suggestion => ({
        insert: kind === "bool" ? `${name} ` : `${name} `,
        label: name,
        detail: description,
        tag: kind,
        done: kind === "bool",
      }),
    );
  return { from, to, title: "Properties", items };
}

function endOfWord(text: string, token: Token, caret: number): number {
  if (token.kind === "string") return caret;
  return caret + (/^[\w.]*/.exec(text.slice(caret))?.[0].length ?? 0);
}

function isOperand(token: Token): boolean {
  if (token.kind === "close") return true;
  return token.kind === "name" || token.kind === "string" || token.kind === "number" || token.kind === "duration";
}

function isJoiner(token?: Token): boolean {
  return token?.text === "&&" || token?.text === "||" || token?.text === "!";
}

/** The property a comparison is about: the name left of its operator. */
function subjectOf(tokens: Token[]): string | undefined {
  const left = tokens.at(-2);
  return left?.kind === "name" ? left.text : undefined;
}
