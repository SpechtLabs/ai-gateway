import { type Field, fields, isField, quote, tokenize } from "./grammar.ts";

export interface Suggestion {
  /** Replaces the text between `from` and `to`. */
  insert: string;
  label: string;
  detail?: string;
}

export interface Completion {
  from: number;
  to: number;
  items: Suggestion[];
}

/** What the page knows about possible values. */
export type KnownValues = Partial<Record<Field, readonly string[]>>;

export const fieldHelp: Record<Field, string> = {
  model: "name contains, such as opus",
  upstream: "where it ran",
  client: "program, such as codex",
  user: "name or ID contains",
  group: "exact name of a group",
  session: "session ID contains",
  status: "error, ok or a number",
  cost: "dollars, such as >1",
  duration: "with a unit, such as >30s",
  after: "from this date on, UTC",
  before: "until this date, UTC",
};

const examples: KnownValues = {
  status: ["error", "ok", "400", "403", "429", "500", "529"],
  cost: [">0.1", ">1", ">10", "<0.01"],
  duration: [">10s", ">1m", ">5m", "<1s"],
};

const limit = 8;

/** Suggests how to continue the query at the caret. */
export function complete(query: string, caret: number, known: KnownValues, now: Date): Completion {
  const token = tokenize(query).find((candidate) => candidate.start <= caret && caret <= candidate.end);

  if (!token || token.name === undefined || caret <= token.start + token.name.length) {
    const from = token?.start ?? caret;
    const typed = query.slice(from, caret).toLowerCase();
    return {
      from,
      // Keep the value when only the name is being changed.
      to: token?.name === undefined ? (token?.end ?? caret) : token.start + token.name.length + 1,
      items: fields
        .filter((field) => field.startsWith(typed))
        .map((field) => ({ insert: `${field}:`, label: `${field}:`, detail: fieldHelp[field] })),
    };
  }

  const { name } = token;
  if (!isField(name) || caret < token.lastValueStart) return { from: caret, to: caret, items: [] };

  const typed = query.slice(token.lastValueStart, caret).replace(/^"/, "").toLowerCase();
  const values = name === "after" || name === "before" ? recentDays(now) : (known[name] ?? examples[name] ?? []);
  const matching = values.filter((value) => value.toLowerCase().includes(typed) && value.toLowerCase() !== typed);
  return {
    from: token.lastValueStart,
    to: token.end,
    items: matching.slice(0, limit).map((value) => ({ insert: quote(value), label: value })),
  };
}

function recentDays(now: Date): string[] {
  return [0, 1, 7, 14, 30, 90].map((days) => new Date(now.getTime() - days * 86_400_000).toISOString().slice(0, 10));
}
