// Tells whose side a failure is on, and turns the health report into what
// the provider page draws.
import type { Break, HealthBucket, HealthReport, Refusal, UsageEvent } from "./api/types.gen.ts";

/**
 * Whose side a failed request is on. The gateway decides it and stores it
 * with the event; `sideOf` below repeats its rule for events from before.
 *
 * - `provider`: a provider didn't answer, answered with its own error, was
 *   too busy, or broke off in the middle of an answer.
 * - `gateway`: the gateway itself failed: an error inside it, or its own
 *   login at a provider was refused.
 * - `rule`: the gateway said no as it was set up to: a budget is used up,
 *   a secret was found in the prompt, or the person sends too much at once.
 * - `request`: the program sent something that can't be answered, such as a
 *   body no provider accepts, or it hung up.
 */
export type Side = NonNullable<UsageEvent["side"]>;

/** How a call to a provider failed. The first four are `state.FailureKind`. */
export type FailureKind = Break["kind"];

export const sides: readonly Side[] = ["gateway", "provider", "rule", "request"];

/** What each side is called, and what it means for the person who reads the page. */
export const sideWords: Record<Side, { name: string; counted: (count: number) => string; about: string }> = {
  gateway: {
    name: "The gateway failed",
    counted: (count) => `${count} inside the gateway`,
    about: "An error in the gateway itself, or its own login at a provider was refused. This one is yours to fix.",
  },
  provider: {
    name: "A provider failed",
    counted: (count) => `${count} at a provider`,
    about: "The provider was too busy, didn't answer in time, answered with an error or broke off mid-answer.",
  },
  rule: {
    name: "Stopped by a rule",
    counted: (count) => `${count} stopped by a rule`,
    about:
      "The gateway said no as an operator set it up to: a used-up budget, a model the person may not use, a blocked account, a limit on requests at once.",
  },
  request: {
    name: "The request was wrong",
    counted: (count) => `${count} wrong ${count === 1 ? "request" : "requests"}`,
    about:
      "The program sent something nobody can answer, such as an unknown model or a prompt that is too long, wasn't signed in, or hung up.",
  },
};

export const kindWords: Record<FailureKind, string> = {
  rate_limit: "was too busy",
  server_error: "answered with an error",
  timeout: "didn't answer in time",
  auth: "refused the gateway's login",
  stream: "broke off mid-answer",
};

/**
 * Whose side a request failed on, from the status the client got and the
 * short code of the event. The gateway writes these codes: `budget`,
 * `refused_<status>` when it says no itself, `upstream_<status>` when it
 * passes on a provider's own error, `upstream_<kind>` when no provider
 * answered, and `upstream_stream_<what>` when an answer broke off. A request
 * that worked has no side.
 *
 * The gateway decides this itself, in `sideOf` of pkg/gateway/execute, and
 * stores it as `side` on the event. This copy serves the mock; keep the two
 * in step.
 */
export function sideOf(status: number, code = ""): Side | undefined {
  if (status < 400) return undefined;
  if (code === "budget") return "rule";
  if (code.startsWith("upstream_")) {
    const rest = code.slice("upstream_".length);
    if (rest === "auth") return "gateway";
    if (!/^\d+$/.test(rest)) return "provider";
    const passed = Number(rest);
    // The provider holds the gateway's key, so a refused login there is not the person's fault.
    // The gateway never passes these on; it answers 502 with `upstream_auth`.
    if ([401, 402, 403, 404].includes(passed) || (passed >= 300 && passed < 400)) return "gateway";
    if (passed === 408 || passed === 429 || passed >= 500) return "provider";
    return "request";
  }
  if (status >= 500) return "gateway";
  if (status === 403 || status === 429) return "rule";
  return "request";
}

/** How a provider's failure is counted, from the short code of an event. */
export function kindOf(code: string): FailureKind | undefined {
  if (!code.startsWith("upstream_")) return undefined;
  const rest = code.slice("upstream_".length);
  if (rest.startsWith("stream")) return "stream";
  if (rest === "rate_limit" || rest === "429" || rest === "529") return "rate_limit";
  if (rest === "timeout" || rest === "408" || rest === "504") return "timeout";
  if (rest === "auth" || rest === "401" || rest === "403") return "auth";
  return "server_error";
}

/**
 * Why the gateway refused a request before it started, by the code the
 * program got, to finish the sentence "refused because ...". The codes are
 * the ones of pkg/protocol. An unknown one is shown as it is.
 */
const refusalReasons: Record<string, string> = {
  budget_exhausted: "a budget was used up",
  budget_excludes_model: "the person's budget doesn't cover the model",
  too_many_requests: "one person sent too many at once",
  quota_full: "everyone together used up a model's quota",
  model_not_allowed: "the person may not use the model",
  account_blocked: "the account is blocked",
  policy_denied: "a policy of the organization said no",
  secret_in_prompt: "the prompt held a secret",
  sign_in_required: "the program wasn't signed in",
  unknown_model: "the model doesn't exist",
  unknown_endpoint: "the address doesn't exist",
  wrong_address: "the request went to the wrong host name",
  invalid_request: "the request couldn't be read",
  unsupported_encoding: "the request was compressed",
  request_too_large: "the request was too large",
  unsupported_by_model: "the model can't do what was asked",
  unsupported_request: "the request doesn't fit the provider's format",
  retention_feature: "a feature isn't known to work without keeping prompts",
  retention_unproven: "no provider confirmed that it keeps no prompts",
  no_provider: "every provider of the model was ruled out",
  gateway_busy: "the gateway had no memory left",
  state_unavailable: "the gateway couldn't check budgets",
  policy_unavailable: "the gateway couldn't evaluate its policy",
  sign_in_unavailable: "the gateway couldn't reach the sign-in service",
  gateway_error: "the gateway failed",
};

export function refusalReason(code: string): string {
  return refusalReasons[code] ?? `of “${code}”`;
}

export interface Step {
  /** Start of the step in milliseconds. */
  start: number;
  requests: number;
  failed: Record<Side, number>;
  /**
   * Requests the gateway refused before they started, by side. They are not
   * part of `requests`, and no usage event stands behind them.
   */
  refused: Record<Side, number>;
  attempts: number;
  failedAttempts: number;
  rescued: number;
  kinds: Partial<Record<FailureKind, number>>;
  /** 0 when no call was answered. */
  firstByteP50Millis: number;
  firstByteP95Millis: number;
}

export function emptySides(): Record<Side, number> {
  return { gateway: 0, provider: 0, rule: 0, request: 0 };
}

export function failedOf(step: Pick<Step, "failed">): number {
  return sides.reduce((sum, side) => sum + step.failed[side], 0);
}

export function refusedOf(step: Pick<Step, "refused">): number {
  return sides.reduce((sum, side) => sum + step.refused[side], 0);
}

/**
 * Every step of the report in order, also the ones without traffic. With a
 * provider it is that provider's steps, without one the sum of all, which
 * has no waiting times: a median of medians would be a made-up number.
 */
export function stepsOf(report: HealthReport, upstream?: string): Step[] {
  const length = report.stepSeconds * 1_000;
  const first = Math.ceil(Date.parse(report.from) / length) * length;
  const steps: Step[] = [];
  for (let start = first; start < Date.parse(report.to); start += length) {
    steps.push({
      start,
      requests: 0,
      failed: emptySides(),
      refused: emptySides(),
      attempts: 0,
      failedAttempts: 0,
      rescued: 0,
      kinds: {},
      firstByteP50Millis: 0,
      firstByteP95Millis: 0,
    });
  }
  for (const bucket of report.buckets) {
    if (upstream !== undefined && bucket.upstream !== upstream) continue;
    const step = steps[Math.round((Date.parse(bucket.start) - first) / length)];
    if (!step) continue;
    add(step, bucket);
    if (upstream !== undefined) {
      step.firstByteP50Millis = bucket.firstByteP50Millis;
      step.firstByteP95Millis = bucket.firstByteP95Millis;
    }
  }
  return steps;
}

function add(step: Step, bucket: HealthBucket): void {
  step.requests += bucket.requests;
  step.attempts += bucket.attempts;
  step.rescued += bucket.rescued;
  for (const side of sides) step.failed[side] += bucket.failed[side] ?? 0;
  // An older gateway doesn't count refusals.
  for (const side of sides) step.refused[side] += bucket.refused?.[side] ?? 0;
  for (const [kind, count] of Object.entries(bucket.failedAttempts) as [FailureKind, number][]) {
    step.kinds[kind] = (step.kinds[kind] ?? 0) + count;
    step.failedAttempts += count;
  }
}

/** Several steps as one. Waiting times are left out, as they can't be added. */
export function sumSteps(steps: Step[]): Step {
  const sum: Step = {
    start: steps[0]?.start ?? 0,
    requests: 0,
    failed: emptySides(),
    refused: emptySides(),
    attempts: 0,
    failedAttempts: 0,
    rescued: 0,
    kinds: {},
    firstByteP50Millis: 0,
    firstByteP95Millis: 0,
  };
  for (const step of steps) {
    sum.requests += step.requests;
    sum.attempts += step.attempts;
    sum.failedAttempts += step.failedAttempts;
    sum.rescued += step.rescued;
    for (const side of sides) sum.failed[side] += step.failed[side];
    for (const side of sides) sum.refused[side] += step.refused[side];
    for (const [kind, count] of Object.entries(step.kinds) as [FailureKind, number][]) {
      sum.kinds[kind] = (sum.kinds[kind] ?? 0) + count;
    }
  }
  return sum;
}

/** The kind of failure a provider had most, if it had any. */
export function mainKind(kinds: Partial<Record<FailureKind, number>>): FailureKind | undefined {
  return (Object.entries(kinds) as [FailureKind, number][]).sort((left, right) => right[1] - left[1])[0]?.[0];
}

/**
 * The waiting time of a stretch of steps in two figures: the middle one of
 * the steps' usual waits, and the middle one of their slow waits. They are
 * rough figures for a sentence. The chart shows the real ones.
 */
export function typicalWait(steps: Step[]): { median: number; slow: number } | undefined {
  const answered = steps.filter((step) => step.firstByteP50Millis > 0);
  if (answered.length === 0) return undefined;
  const middle = (values: number[]) => [...values].sort((left, right) => left - right)[Math.floor(values.length / 2)];
  return {
    median: middle(answered.map((step) => step.firstByteP50Millis)),
    slow: middle(answered.map((step) => step.firstByteP95Millis)),
  };
}

export interface Verdict {
  requests: number;
  failed: Record<Side, number>;
  /** Requests the gateway refused before they started. They come on top of `requests`. */
  refused: number;
  /** The same by the code the program got, most frequent first. */
  refusals: Refusal[];
  /** The provider with the most failed calls, when one has any, and the stretch of time in which most of them fell. */
  worst?: { upstream: string; failedAttempts: number; rescued: number; kind?: FailureKind; from: number; to: number };
}

/** The short answer to "did it fail because of us or because of a provider?". */
export function verdictOf(report: HealthReport): Verdict {
  const all = sumSteps(stepsOf(report));
  const refusals = [...(report.refusals ?? [])].sort((left, right) => right.count - left.count);
  const verdict: Verdict = { requests: all.requests, failed: all.failed, refused: refusedOf(all), refusals };
  const names = [...new Set(report.buckets.map((bucket) => bucket.upstream))].filter(Boolean);
  for (const upstream of names) {
    const steps = stepsOf(report, upstream);
    const sum = sumSteps(steps);
    if (sum.failedAttempts === 0 || sum.failedAttempts <= (verdict.worst?.failedAttempts ?? 0)) continue;
    // The stretch around the worst step, as far as calls kept failing.
    const worst = steps.reduce(
      (best, step, index) => (step.failedAttempts > steps[best].failedAttempts ? index : best),
      0,
    );
    let [first, last] = [worst, worst];
    while (first > 0 && steps[first - 1].failedAttempts > 0) first--;
    while (last + 1 < steps.length && steps[last + 1].failedAttempts > 0) last++;
    verdict.worst = {
      upstream,
      failedAttempts: sum.failedAttempts,
      rescued: sum.rescued,
      kind: mainKind(sum.kinds),
      from: steps[first].start,
      to: steps[last].start + report.stepSeconds * 1_000,
    };
  }
  return verdict;
}

/** The breaks of one provider that overlap a time, newest first. */
export function breaksOf(breaks: Break[], upstream: string): Break[] {
  return breaks
    .filter((entry) => entry.upstream === upstream)
    .sort((left, right) => Date.parse(right.openedAt) - Date.parse(left.openedAt));
}

/** Too few calls say nothing about a share. Below this a share isn't judged. */
export const fewestToJudge = 20;
