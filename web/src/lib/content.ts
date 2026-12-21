// Turns a stored request or answer into something to read: who said what,
// which tools were called and what they returned. The three formats differ in
// where they keep that, and this reads all three. What it doesn't know stays
// visible as raw JSON, so nothing is hidden by a format the UI is behind on.
import type { StoredBody } from "./api/types.gen";

export interface Part {
  kind: "text" | "thinking" | "tool_call" | "tool_result" | "other";
  /** The words, or the JSON of the arguments or of an unknown block. */
  text: string;
  /** The tool's name, or the type of an unknown block. */
  name?: string;
}

export interface Turn {
  role: "system" | "user" | "assistant" | "tool";
  parts: Part[];
}

export interface Readable {
  /** Model, token limit and the like, as short facts. */
  settings: [string, string][];
  /** The names of the tools the program offered. */
  tools: string[];
  turns: Turn[];
}

type Json = Record<string, unknown>;

const isObject = (value: unknown): value is Json =>
  typeof value === "object" && value !== null && !Array.isArray(value);
const list = (value: unknown): unknown[] => (Array.isArray(value) ? value : []);
const pretty = (value: unknown) => (typeof value === "string" ? value : JSON.stringify(value, null, 2));

/** Arguments come as JSON text in two of the formats. Shown indented when they parse. */
function argumentsOf(value: unknown): string {
  if (typeof value !== "string") return pretty(value ?? {});
  try {
    return JSON.stringify(JSON.parse(value), null, 2);
  } catch {
    return value;
  }
}

/** The blocks of a message in any of the formats. */
function partsOf(content: unknown): Part[] {
  if (typeof content === "string") return content ? [{ kind: "text", text: content }] : [];
  return list(content).flatMap((block): Part[] => {
    if (typeof block === "string") return [{ kind: "text", text: block }];
    if (!isObject(block)) return [];
    switch (block.type) {
      case "text":
      case "input_text":
      case "output_text":
      case "summary_text":
        return [{ kind: "text", text: String(block.text ?? "") }];
      case "thinking":
        return [{ kind: "thinking", text: String(block.thinking ?? "") }];
      case "tool_use":
      case "server_tool_use":
        return [{ kind: "tool_call", name: String(block.name ?? ""), text: argumentsOf(block.input) }];
      case "tool_result":
        return [
          {
            kind: "tool_result",
            text: partsOf(block.content)
              .map(({ text }) => text)
              .join("\n"),
          },
        ];
      default:
        return [{ kind: "other", name: String(block.type ?? "block"), text: pretty(block) }];
    }
  });
}

const roles = new Set(["system", "user", "assistant", "tool"]);
const roleOf = (value: unknown): Turn["role"] =>
  value === "developer" ? "system" : roles.has(String(value)) ? (value as Turn["role"]) : "user";

/** A message of the Messages or the Chat format. */
function messageTurns(message: unknown): Turn[] {
  if (!isObject(message)) return [];
  const parts = partsOf(message.content);
  for (const call of list(message.tool_calls)) {
    if (!isObject(call) || !isObject(call.function)) continue;
    parts.push({
      kind: "tool_call",
      name: String(call.function.name ?? ""),
      text: argumentsOf(call.function.arguments),
    });
  }
  if (message.role === "tool") {
    return [{ role: "tool", parts: parts.map((part) => ({ ...part, kind: "tool_result" as const })) }];
  }
  // The Messages format hands a tool's result back inside a user message.
  const results = parts.filter(({ kind }) => kind === "tool_result");
  const rest = parts.filter(({ kind }) => kind !== "tool_result");
  return [
    ...(results.length ? [{ role: "tool" as const, parts: results }] : []),
    ...(rest.length ? [{ role: roleOf(message.role), parts: rest }] : []),
  ];
}

/** An item of the Responses format. */
function itemTurns(item: unknown): Turn[] {
  if (typeof item === "string") return [{ role: "user", parts: [{ kind: "text", text: item }] }];
  if (!isObject(item)) return [];
  switch (item.type) {
    case undefined:
    case "message":
      return messageTurns(item);
    case "function_call":
      return [
        {
          role: "assistant",
          parts: [{ kind: "tool_call", name: String(item.name ?? ""), text: argumentsOf(item.arguments) }],
        },
      ];
    case "function_call_output":
      return [{ role: "tool", parts: [{ kind: "tool_result", text: pretty(item.output ?? "") }] }];
    case "reasoning": {
      const parts = partsOf(item.summary).map((part) => ({ ...part, kind: "thinking" as const }));
      return parts.length ? [{ role: "assistant", parts }] : [];
    }
    default:
      return [{ role: "assistant", parts: [{ kind: "other", name: String(item.type), text: pretty(item) }] }];
  }
}

const settingNames: [string, string][] = [
  ["model", "Model"],
  ["max_tokens", "Longest answer"],
  ["max_output_tokens", "Longest answer"],
  ["max_completion_tokens", "Longest answer"],
  ["temperature", "Temperature"],
  ["stream", "Streamed"],
  ["stop_reason", "Stopped because"],
  ["status", "Status"],
];

function toolNames(tools: unknown): string[] {
  return list(tools).flatMap((tool) => {
    if (!isObject(tool)) return [];
    const name = tool.name ?? (isObject(tool.function) ? tool.function.name : undefined) ?? tool.type;
    return name ? [String(name)] : [];
  });
}

/**
 * Reads a body. Returns nothing when the text is no JSON object, which is
 * what a body that was cut off is: then only the raw text can be shown.
 */
export function readable(stored: StoredBody): Readable | undefined {
  let body: unknown;
  try {
    body = JSON.parse(stored.body);
  } catch {
    return undefined;
  }
  if (!isObject(body)) return undefined;

  const turns: Turn[] = [];
  const system = partsOf(body.system ?? body.instructions);
  if (system.length) turns.push({ role: "system", parts: system });

  // A request has `messages` or `input`. An answer has `content`, `choices` or `output`.
  for (const message of list(body.messages)) turns.push(...messageTurns(message));
  if (typeof body.input === "string") turns.push(...itemTurns(body.input));
  for (const item of list(body.input)) turns.push(...itemTurns(item));
  if (body.role === "assistant" || (body.type === "message" && body.content)) turns.push(...messageTurns(body));
  for (const choice of list(body.choices)) if (isObject(choice)) turns.push(...messageTurns(choice.message));
  for (const item of list(body.output)) turns.push(...itemTurns(item));

  const settings = settingNames.flatMap(([key, name]): [string, string][] =>
    body[key] === undefined || body[key] === null ? [] : [[name, String(body[key])]],
  );
  return { settings, tools: toolNames(body.tools), turns };
}

/** Text longer than this is folded, so that one pasted file doesn't bury the conversation. */
export const foldAbove = 600;

/** The start of a long text, cut at a line end or a space where one is near. */
export function startOf(text: string, length = foldAbove): string {
  if (text.length <= length) return text;
  const cut = text.slice(0, length);
  const stop = Math.max(cut.lastIndexOf("\n"), cut.lastIndexOf(" "));
  return stop > length * 0.6 ? cut.slice(0, stop) : cut;
}

/** Bytes for people: 512 B, 3.4 kB, 1.2 MB. */
export function bytes(size: number): string {
  if (size < 1_000) return `${size} B`;
  if (size < 1_000_000) return `${(size / 1_000).toFixed(size < 10_000 ? 1 : 0)} kB`;
  return `${(size / 1_000_000).toFixed(1)} MB`;
}
