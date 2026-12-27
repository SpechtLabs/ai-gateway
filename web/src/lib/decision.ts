// What is worth saying about a routing decision. Most requests go to the
// first provider, are answered on the first try and are changed by nothing.
// Those get one line. Only a decision in which something happened is told
// step by step.
import type { Decision, DecisionAttempt } from "./api/types.gen";

/** Whether nothing happened that a person would need to follow. */
export function isPlain(decision: Decision): boolean {
  const called = decision.candidates.filter(({ outcome }) => outcome === "called");
  return (
    !decision.refused &&
    !decision.zeroRetention &&
    !decision.renamed &&
    decision.attempts.length <= 1 &&
    decision.attempts.every((attempt) => !resultOf(attempt).failed) &&
    !decision.changes?.length &&
    decision.candidates.every(({ outcome }) => outcome !== "skipped") &&
    called.length <= 1 &&
    (called.length === 0 || decision.candidates[0] === called[0])
  );
}

/**
 * The provider that answered, or that was called last. A request from before
 * the gateway kept its candidates only has its calls.
 */
export function chosenOf(decision: Decision): { upstream: string; first: boolean } | undefined {
  const called = decision.candidates.findLast(({ outcome }) => outcome === "called");
  if (called) return { upstream: called.upstream, first: decision.candidates[0] === called };
  const last = decision.attempts.at(-1);
  return last && { upstream: last.upstream, first: false };
}

const failures: Record<NonNullable<DecisionAttempt["error"]>, string> = {
  rate_limit: "too busy",
  server_error: "an error",
  timeout: "no answer in time",
  auth: "login refused",
  stream: "broke off",
};

/** How a call ended, in a few words. A call without a status got no answer at all. */
export function resultOf(attempt: DecisionAttempt): { words: string; failed: boolean } {
  const failed = attempt.status === 0 || attempt.status >= 400 || attempt.error !== undefined;
  const how = attempt.error ? failures[attempt.error] : undefined;
  if (attempt.status === 0) return { words: how ?? "no answer", failed };
  return { words: how ? `status ${attempt.status}, ${how}` : `status ${attempt.status}`, failed };
}

/**
 * The request ID a filter asks for, when that is all it asks. The program gets
 * the ID of a refused request in `X-Aigw-Request-Id`, and such a request is in
 * no list, so this is the way to it.
 */
export function requestIdIn(filter: string): string | undefined {
  const [, quoted, bare] = /^\s*(?:request\s*==\s*"([^"]+)"|([0-9a-f]{8}-[0-9a-f-]{27}))\s*$/i.exec(filter) ?? [];
  return quoted ?? bare;
}

/** The whole decision as text, for pasting into a ticket. Codes are included, because support searches by them. */
export function decisionText(decision: Decision): string {
  const lines = [`Asked for ${decision.requestedModel}, ran as ${decision.model}.`];
  const reason = (label: string, entry?: { code: string; sentence: string }) =>
    entry && lines.push(`${label}: ${entry.sentence} [${entry.code}]`);
  if (decision.refused) {
    const answer = decision.status
      ? ` Answered with status ${decision.status}${decision.error ? `, ${decision.error}` : ""}.`
      : "";
    lines.push(`Refused: ${decision.refused.sentence} [${decision.refused.code}]${answer}`);
  }
  reason("Name", decision.renamed);
  reason("Allowed", decision.allowed);
  reason("Routed", decision.routed);
  if (decision.zeroRetention) lines.push("Kept nowhere: a rule says that nobody may store this request.");
  decision.candidates.forEach((candidate, index) => {
    const why = candidate.reason ? `: ${candidate.reason.sentence} [${candidate.reason.code}]` : "";
    lines.push(`Provider ${index + 1}, ${candidate.upstream}, ${candidate.outcome}${why}`);
  });
  decision.attempts.forEach((attempt, index) => {
    const id = attempt.providerRequestId ? `, provider's ID ${attempt.providerRequestId}` : "";
    const next = attempt.next ? `. Then: ${attempt.next.sentence} [${attempt.next.code}]` : "";
    const as = attempt.modelId ? ` as ${attempt.modelId}` : "";
    const at = attempt.endpoint ? ` on ${attempt.endpoint}` : "";
    lines.push(
      `Try ${index + 1}, ${attempt.upstream}${as}${at}: ${resultOf(attempt).words} after ${attempt.durationMillis} ms${id}${next}`,
    );
  });
  for (const change of decision.changes ?? []) reason("Changed", change);
  for (const charge of decision.budgets ?? []) {
    lines.push(
      `Budget ${charge.name}: reserved $${(charge.reservedMicros / 1e6).toFixed(4)}, settled $${(charge.settledMicros / 1e6).toFixed(4)}`,
    );
  }
  return lines.join("\n");
}
