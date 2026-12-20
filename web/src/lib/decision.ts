// What is worth saying about a routing decision. Most requests go to the
// first provider, are answered on the first try and are changed by nothing.
// Those get one line. Only a decision in which something happened is told
// step by step.
import type { Decision } from "./api/pending";

/** Whether nothing happened that a person would need to follow. */
export function isPlain(decision: Decision): boolean {
  const called = decision.candidates.filter(({ outcome }) => outcome === "called");
  return (
    !decision.renamed &&
    decision.attempts.length <= 1 &&
    (decision.attempts[0]?.status ?? 200) < 400 &&
    !decision.changes?.length &&
    decision.candidates.every(({ outcome }) => outcome !== "skipped") &&
    called.length <= 1 &&
    (called.length === 0 || decision.candidates[0] === called[0])
  );
}

/** The provider that answered, or that was called last. */
export function chosenOf(decision: Decision) {
  return decision.candidates.findLast(({ outcome }) => outcome === "called");
}

/** The whole decision as text, for pasting into a ticket. Codes are included, because support searches by them. */
export function decisionText(decision: Decision): string {
  const lines = [`Asked for ${decision.requestedModel}, ran as ${decision.model}.`];
  const reason = (label: string, entry?: { code: string; sentence: string }) =>
    entry && lines.push(`${label}: ${entry.sentence} [${entry.code}]`);
  reason("Name", decision.renamed);
  reason("Allowed", decision.allowed);
  decision.candidates.forEach((candidate, index) => {
    const why = candidate.reason ? `: ${candidate.reason.sentence} [${candidate.reason.code}]` : "";
    lines.push(`Provider ${index + 1}, ${candidate.upstream}, ${candidate.outcome}${why}`);
  });
  decision.attempts.forEach((attempt, index) => {
    const id = attempt.providerRequestId ? `, provider's ID ${attempt.providerRequestId}` : "";
    const next = attempt.next ? `. Then: ${attempt.next.sentence} [${attempt.next.code}]` : "";
    lines.push(
      `Try ${index + 1}, ${attempt.upstream}: status ${attempt.status} after ${attempt.durationMillis} ms${id}${next}`,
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
