// Writes src/lib/api/types.gen.ts from the Go structs in api/v1alpha1.
// A test runs the same conversion and fails when the file is out of date.
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const goDirectory = join(import.meta.dirname, "../../api/v1alpha1");

export const generatedFile = join(import.meta.dirname, "../src/lib/api/types.gen.ts");

// Some strings have a fixed set of values that Go only names in comments.
const unions: Record<string, string> = {
  "Me.role": '"user" | "viewer" | "admin"',
  "UsageEvent.kind": '"final" | "partial" | "estimated"',
  "UsageEvent.side": '"provider" | "gateway" | "rule" | "request"',
  "Attempt.kind": '"rate_limit" | "server_error" | "timeout" | "auth" | "stream"',
  "Failover.kind": '"rate_limit" | "server_error" | "timeout" | "auth" | "stream"',
  "Break.kind": '"rate_limit" | "server_error" | "timeout" | "auth" | "stream"',
  "User.source": '"signIn" | "scim" | "both"',
  "Group.source": '"scim" | "token"',
  "DecisionCandidate.outcome": '"called" | "skipped" | "unused"',
  "UsageEvent.content": '"readable" | "restricted"',
  "UsageEvent.contentNotKept": '"policy" | "expired" | "pending"',
  "DecisionAttempt.error": '"rate_limit" | "server_error" | "timeout" | "auth" | "stream"',
  "StoredBody.format": '"messages" | "responses" | "chat"',
  "Error.code": '"account_deactivated" | "account_not_provisioned"',
  "ClientAuthorization.known": '"entered" | "document" | "registered"',
  "ToolServer.tools": '"pinned" | "open"',
  "ReviewedTool.state": '"approved" | "new" | "changed" | "gone" | "revoked"',
};

const scalars: Record<string, string> = {
  string: "string",
  bool: "boolean",
  int: "number",
  int64: "number",
  float64: "number",
  any: "unknown",
  "time.Time": "string",
  // JSON as it is, which a view reads field by field.
  "json.RawMessage": "Record<string, unknown>",
};

function convert(goType: string, known: Set<string>): string {
  const scalar = scalars[goType];
  if (scalar) return scalar;
  if (goType.startsWith("*")) return convert(goType.slice(1), known);
  if (goType.startsWith("[]")) return `${convert(goType.slice(2), known)}[]`;
  if (goType.startsWith("map[string]")) {
    return `Record<string, ${convert(goType.slice("map[string]".length), known)}>`;
  }
  if (known.has(goType)) return goType;
  throw new Error(`gen-types doesn't know the Go type ${goType}. Add it to scripts/gen-types.ts.`);
}

function docComment(lines: string[], indent: string): string[] {
  return lines.length ? [`${indent}/** ${lines.join(" ")} */`] : [];
}

export function generate(): string {
  const source = readdirSync(goDirectory)
    .filter((name) => name.endsWith(".go") && !name.endsWith("_test.go"))
    .sort()
    .map((name) => readFileSync(join(goDirectory, name), "utf8"))
    .join("\n");

  const known = new Set([...source.matchAll(/^type (\w+) struct/gm)].map((match) => match[1]));
  const out = [
    "// Written by scripts/gen-types.ts from api/v1alpha1. Don't edit it.",
    "// Run `mise run web:types` after a change to the Go types.",
  ];
  const arrays = new Set<string>();

  let comment: string[] = [];
  let struct = "";
  let embedded: string[] = [];
  let body: string[] = [];

  for (const line of source.split("\n").map((raw) => raw.trim())) {
    if (line.startsWith("//")) {
      comment.push(line.slice(2).trim());
      continue;
    }
    const opening = /^type (\w+) struct \{$/.exec(line);
    if (opening) {
      struct = opening[1];
      embedded = [];
      body = [];
      out.push("", ...docComment(comment, ""));
    } else if (struct && line === "}") {
      const base = embedded.length ? ` extends ${embedded.join(", ")}` : "";
      out.push(`export interface ${struct}${base} {`, ...body, "}");
      struct = "";
    } else if (struct && line) {
      const field = /^(\w+)\s+(\S+)\s+`json:"(\w+)(,omitempty|,omitzero)?"`$/.exec(line);
      if (field) {
        const [, , goType, name, omit] = field;
        const type = unions[`${struct}.${name}`] ?? convert(goType, known);
        if (goType.startsWith("[]")) arrays.add(name);
        body.push(...docComment(comment, "  "), `  ${name}${omit ? "?" : ""}: ${type};`);
      } else if (known.has(line)) {
        embedded.push(line);
      } else {
        throw new Error(`gen-types can't read this line of ${struct}: ${line}`);
      }
    }
    comment = [];
  }

  out.push(
    "",
    "/** Fields that hold lists. Go writes an empty list as null unless the server takes care. */",
    "export const arrayFields: ReadonlySet<string> = new Set([",
    ...[...arrays].sort().map((name) => `  "${name}",`),
    "]);",
    "",
  );
  return out.join("\n");
}

if (import.meta.main) writeFileSync(generatedFile, generate());
