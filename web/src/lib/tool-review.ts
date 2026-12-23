import type { ReviewedTool, ToolDefinition, ToolReview } from "@/lib/api/types.gen";

/** What a tool does to the world, as its server claims. */
export type Access = "reads" | "writes" | "deletes";

/** A tool that doesn't say it only reads may write, and one that doesn't deny it may delete. */
export function accessOf(definition: ToolDefinition): Access {
  if (definition.readOnly) return "reads";
  return definition.destructive ? "deletes" : "writes";
}

export const accessWords: Record<Access, string> = { reads: "Reads", writes: "Writes", deletes: "Can delete" };

/** Whether a tool waits for an administrator. */
export function waits(tool: ReviewedTool): boolean {
  return tool.state === "new" || tool.state === "changed" || tool.state === "gone";
}

/** The form of a tool a reviewer decides about: what the server offers, or what is approved once it is gone. */
export function shown(tool: ReviewedTool): ToolDefinition | undefined {
  return tool.offered ?? tool.approved;
}

/** The text a model reads as its instruction for the tool. */
export function describe(definition?: ToolDefinition): string {
  const text = definition?.definition.description;
  return typeof text === "string" ? text : "";
}

/** Everything of a definition but its name and description, one field per line. */
export function rest(definition?: ToolDefinition): string {
  if (!definition) return "";
  const { name: _name, description: _description, ...other } = definition.definition;
  return Object.keys(other).length ? JSON.stringify(other, null, 2) : "";
}

/** Which parts of a tool its server changed since the approval. */
export function changes(tool: ReviewedTool): string[] {
  const { approved, offered } = tool;
  if (!approved || !offered) return [];
  const part = (definition: ToolDefinition, key: string) => JSON.stringify(definition.definition[key] ?? null);
  const found: string[] = [];
  if (describe(approved) !== describe(offered)) found.push("description");
  if (part(approved, "inputSchema") !== part(offered, "inputSchema")) found.push("parameters");
  if (part(approved, "annotations") !== part(offered, "annotations")) found.push("annotations");
  const others = new Set([...Object.keys(approved.definition), ...Object.keys(offered.definition)]);
  for (const key of ["name", "description", "inputSchema", "annotations"]) others.delete(key);
  if ([...others].some((key) => part(approved, key) !== part(offered, key))) found.push("other fields");
  return found;
}

export interface Part {
  text: string;
  change: "same" | "added" | "removed";
}

// Above this many comparisons the two texts are shown whole, one after the other.
const mostWork = 4_000_000;

/** The longest common run of pieces, as the pieces of both texts in order. */
function diff(before: string[], after: string[]): Part[] {
  if (before.length * after.length > mostWork) {
    return [
      { text: before.join(""), change: "removed" },
      { text: after.join(""), change: "added" },
    ];
  }
  const width = after.length + 1;
  const common = new Uint32Array((before.length + 1) * width);
  for (let left = before.length - 1; left >= 0; left--) {
    for (let right = after.length - 1; right >= 0; right--) {
      common[left * width + right] =
        before[left] === after[right]
          ? common[(left + 1) * width + right + 1] + 1
          : Math.max(common[(left + 1) * width + right], common[left * width + right + 1]);
    }
  }
  const parts: Part[] = [];
  const push = (text: string, change: Part["change"]) => {
    const last = parts.at(-1);
    if (last?.change === change) last.text += text;
    else parts.push({ text, change });
  };
  let [left, right] = [0, 0];
  while (left < before.length && right < after.length) {
    if (before[left] === after[right]) {
      push(before[left++], "same");
      right++;
    } else if (common[(left + 1) * width + right] >= common[left * width + right + 1]) {
      push(before[left++], "removed");
    } else {
      push(after[right++], "added");
    }
  }
  while (left < before.length) push(before[left++], "removed");
  while (right < after.length) push(after[right++], "added");
  return parts;
}

/** What changed between two texts, word by word. The spaces between words are pieces too. */
export function diffWords(before: string, after: string): Part[] {
  const pieces = (text: string) => text.split(/(\s+)/).filter(Boolean);
  return diff(pieces(before), pieces(after));
}

/** What changed between two texts, line by line. */
export function diffLines(before: string, after: string): Part[] {
  const lines = (text: string) => (text ? text.split("\n").map((line) => `${line}\n`) : []);
  return diff(lines(before), lines(after));
}

export interface Row extends Part {
  /** Where the piece starts in its own text, which names it among its neighbors. */
  id: string;
}

/** The pieces of a diff, each with a name that stays the same while the texts do. */
export function rows(parts: readonly Part[], byLine = false): Row[] {
  const found: Row[] = [];
  let offset = 0;
  for (const { text, change } of parts) {
    for (const piece of byLine ? text.replace(/\n$/, "").split("\n") : [text]) {
      found.push({ id: `${change}${offset}`, text: piece, change });
      offset += piece.length + 1;
    }
  }
  return found;
}

/** The sentence that answers the page: is there something to decide? */
export function reviewLead(review: ToolReview): string {
  const approved = review.tools.filter((tool) => tool.approved && tool.state !== "revoked").length;
  const people = approved === 1 ? "People get 1 tool" : `People get ${approved} tools`;
  if (review.waiting === 0) {
    return approved === 0 && !review.checkedAt
      ? "No tool is approved, so nobody gets one from this server."
      : `${people}. Nothing waits for a decision.`;
  }
  return `${review.waiting === 1 ? "1 tool waits" : `${review.waiting} tools wait`} for a decision. ${people} meanwhile.`;
}

export function reviewHref(key: string): string {
  return `/tools/review?server=${encodeURIComponent(key)}`;
}

export function toolsPath(key: string): string {
  return `/api/v1/mcp/servers/${encodeURIComponent(key)}/tools`;
}
