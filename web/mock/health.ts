// Who a failure belongs to, which providers a request tried, and the health
// report built from that, the way `GET /api/v1/health` of the gateway does.
import type {
  Attempt,
  Break,
  Failover,
  HealthBucket,
  HealthReport,
  Refusal,
  UsageEvent,
  User,
} from "../src/lib/api/types.gen.ts";
import { emptySides, type FailureKind, kindOf, sideOf } from "../src/lib/health.ts";
import { emptyUsage } from "../src/lib/usage.ts";
import { uuid7 } from "./ids.ts";

const minute = 60_000;

/** Where a model goes when its first provider fails. */
function secondOf(model: string): string | undefined {
  if (model.startsWith("claude-fable")) return undefined;
  if (model.startsWith("claude")) return "foundry-claude";
  return model === "gpt-6.1-sol" ? "foundry-gpt" : undefined;
}

/**
 * Gives every event its side and the providers it tried, and stages three
 * incidents so that the provider page has something to show: an outage of
 * `bedrock` for Claude that lasted 50 minutes, and two models that are out
 * right now. Returns the breaks that belong to them.
 */
export function stageFailures(events: UsageEvent[], users: User[], now: number, random: () => number): Break[] {
  const at = (time: number) => new Date(time).toISOString();
  const affected = (event: UsageEvent) =>
    event.status === 200 && event.upstream === "bedrock" && event.model.startsWith("claude");

  // A build job asks around the clock, so that nights and weekends aren't empty.
  const robot = users.find(({ groups }) => groups.includes("ci")) ?? users[0];
  const steady = ["claude-sonnet-5-5", "claude-haiku-5-5", "claude-sonnet-5-5", "gpt-6.2-sol", "claude-opus-5-5"];
  for (let time = now - 7 * 24 * 60 * minute; time < now - minute; time += (0.4 + random() * 2.2) * minute) {
    const model = steady[Math.floor(random() * steady.length)];
    const output = Math.round(60 + random() * 500);
    const firstByte = Math.round(700 + random() * 2_400 + (random() < 0.05 ? 3_000 : 0));
    events.push({
      cursor: 0,
      requestId: uuid7(time, random),
      startedAt: at(time),
      user: robot.id,
      userName: robot.name,
      groups: robot.groups,
      client: "claude-code",
      clientVersion: "2.1.350",
      endpoint: "/v1/messages",
      requestedModel: model,
      model,
      upstream: "bedrock",
      retention: "standard",
      status: 200,
      firstByteMillis: firstByte,
      durationMillis: firstByte + output * 14,
      attempts: random() < 0.004 ? 2 : 1,
      usage: { ...emptyUsage(), input: 300, cacheRead: 9_000, output },
      costMicros: Math.round(900 + output * 12),
      kind: "final",
    });
  }

  // The outage is put where it hurts: the busiest 50 minutes of the last day.
  const length = 50 * minute;
  let start = now - 5 * 60 * minute;
  let most = -1;
  for (let candidate = now - 23 * 60 * minute; candidate < now - 2 * 60 * minute; candidate += 10 * minute) {
    const busy = events.filter((event) => {
      const time = Date.parse(event.startedAt);
      return time >= candidate && time < candidate + length && affected(event);
    }).length;
    if (busy > most) [most, start] = [busy, candidate];
  }

  const fail = (event: UsageEvent, status: number, code: string, tried: Attempt[]) => {
    Object.assign(event, { status, error: code, tried, attempts: tried.length, usage: emptyUsage(), costMicros: 0 });
    event.firstByteMillis = tried.reduce((sum, attempt) => sum + attempt.millis, 0);
    event.durationMillis = event.firstByteMillis + 5;
    event.kind = "final";
  };

  let example: string | undefined;
  for (const event of events) {
    const time = Date.parse(event.startedAt);
    if (time < start || time >= start + length || !affected(event)) continue;
    const since = time - start;
    // The gateway tries bedrock until five calls in a row failed, and then again every five minutes.
    const trying = since < 3 * minute || since % (5 * minute) < 40_000;
    if (trying) {
      const timeout: Attempt = { upstream: "bedrock", kind: "timeout", millis: 10_000 };
      if (random() < 0.75) {
        event.tried = [timeout, { upstream: "foundry-claude", millis: event.firstByteMillis }];
        event.upstream = "foundry-claude";
        event.attempts = 2;
        event.firstByteMillis += timeout.millis;
        event.durationMillis += timeout.millis;
      } else {
        fail(event, 504, "upstream_timeout", [timeout, { ...timeout, upstream: "foundry-claude" }]);
        example = event.requestId;
      }
    } else {
      // While bedrock is passed over, the second provider takes everything and is slower for it.
      event.upstream = "foundry-claude";
      event.firstByteMillis = Math.round(event.firstByteMillis * 1.7);
      if (random() < 0.06) {
        fail(event, 429, "upstream_429", [
          { upstream: "foundry-claude", kind: "rate_limit", status: 429, millis: 180 },
        ]);
      }
    }
  }

  // Two models are out right now. A build job keeps asking for them.
  const inject = (ago: number, model: string, status: number, code: string | undefined, tried: Attempt[]) => {
    const firstByte = tried.reduce((sum, attempt) => sum + attempt.millis, 0);
    const event: UsageEvent = {
      cursor: 0,
      requestId: uuid7(now - ago, random),
      startedAt: at(now - ago),
      user: robot.id,
      userName: robot.name,
      groups: robot.groups,
      client: "claude-code",
      clientVersion: "2.1.350",
      endpoint: "/v1/messages",
      requestedModel: model,
      model,
      upstream: tried[tried.length - 1].upstream,
      retention: "standard",
      status,
      error: code,
      firstByteMillis: firstByte,
      durationMillis: firstByte + (status < 400 ? 4_000 : 5),
      attempts: tried.length,
      usage: status < 400 ? { ...emptyUsage(), input: 900, cacheRead: 14_000, output: 420 } : emptyUsage(),
      costMicros: status < 400 ? 24_000 : 0,
      kind: "final",
      tried,
    };
    events.push(event);
    return event;
  };
  const busy: Attempt = { upstream: "bedrock", kind: "rate_limit", status: 429, millis: 140 };
  const lunaFailures = [5.4, 4.6, 3.8].map((ago) =>
    inject(ago * minute, "gpt-6-luna", 429, "upstream_429", [busy, { ...busy, millis: 160 }]),
  );
  for (const ago of [9.5, 8.1, 7.2, 6.3]) {
    inject(ago * minute, "gpt-6-luna", 200, undefined, [{ upstream: "bedrock", millis: 900 + ago * 40 }]);
  }
  const overloaded: Attempt = { upstream: "bedrock", kind: "server_error", status: 529, millis: 320 };
  const opusFailures = [2.9, 2.4, 2.1, 1.6, 1.2].map((ago) =>
    inject(ago * minute, "claude-opus-5-5", 200, undefined, [
      overloaded,
      { upstream: "foundry-claude", millis: 2_300 },
    ]),
  );

  // Everything else: one call that was answered, or the failure the event already has.
  for (const event of events) {
    event.side = sideOf(event.status, event.error);
    if (event.tried) continue;
    const answered: Attempt = { upstream: event.upstream, millis: event.firstByteMillis };
    const kind = kindOf(event.error ?? "");
    if (!event.error?.startsWith("upstream_") && (event.side === "rule" || event.side === "gateway" || event.error)) {
      // The gateway ended these itself and called nobody.
      event.tried = [];
      event.upstream = "";
    } else if (event.status >= 400 && kind) {
      const failed: Attempt = { upstream: event.upstream, kind, status: event.status, millis: event.firstByteMillis };
      const second = secondOf(event.model);
      event.tried = second && event.upstream !== second ? [failed, { ...failed, upstream: second }] : [failed, failed];
      event.attempts = event.tried.length;
    } else if (event.status >= 400) {
      event.tried = [{ ...answered, status: event.status }];
      event.attempts = 1;
    } else if (event.attempts > 1) {
      const second = secondOf(event.model);
      const first = second && event.upstream === second ? "bedrock" : event.upstream;
      const failed: Attempt = { upstream: first, kind: random() < 0.6 ? "rate_limit" : "server_error", millis: 260 };
      event.tried = [failed, answered];
      event.attempts = 2;
    } else {
      event.tried = [answered];
    }
  }

  return [
    {
      upstream: "bedrock",
      model: "claude-opus-5-5",
      openedAt: at(now - 1.1 * minute),
      until: at(now + 4 * minute),
      kind: "server_error",
      failures: 5,
      lastStatus: 529,
      lastMessage: "overloaded_error: Overloaded",
      lastRequestId: opusFailures.at(-1)?.requestId,
    },
    {
      upstream: "bedrock",
      model: "gpt-6-luna",
      openedAt: at(now - 3.6 * minute),
      until: at(now + 1.4 * minute),
      kind: "rate_limit",
      failures: 3,
      lastStatus: 429,
      lastMessage: "Too many tokens per minute for this model. Try again later.",
      lastRequestId: lunaFailures.at(-1)?.requestId,
    },
    ...["claude-sonnet-5-5", "claude-opus-5-5", "claude-haiku-5-5"].map(
      (model, index): Break => ({
        upstream: "bedrock",
        model,
        openedAt: at(start + (2.4 + index * 0.4) * minute),
        closedAt: at(start + length + index * 20_000),
        until: at(start + length - minute),
        kind: "timeout",
        failures: 5,
        lastMessage: "No first byte within 10 seconds.",
        lastRequestId: example,
      }),
    ),
  ];
}

function percentile(sorted: number[], share: number): number {
  if (sorted.length === 0) return 0;
  return sorted[Math.min(sorted.length - 1, Math.floor(sorted.length * share))];
}

/** The health report as the gateway should serve it one day. */
/** Requests the gateway refused before they started, in one minute and with one code. */
export interface MockRefusal extends Refusal {
  /** The start of the minute in milliseconds. */
  minute: number;
}

/**
 * The gateway keeps no event for a request it refuses before it starts. It
 * counts them, by minute, side and code. This invents a week of such counts:
 * a steady trickle in working hours, one afternoon in which somebody's agent
 * kept asking against a used-up budget, and a few minutes in which the
 * gateway couldn't check budgets at all.
 */
export function stageRefusals(now: number, random: () => number): MockRefusal[] {
  const refusals: MockRefusal[] = [];
  const some = (most: number) => 1 + Math.floor(random() * most);
  const kinds: [string, Refusal["side"], number, number][] = [
    ["budget_exhausted", "rule", 0.02, 3],
    ["too_many_requests", "rule", 0.006, 4],
    ["model_not_allowed", "rule", 0.004, 1],
    ["sign_in_required", "request", 0.008, 2],
    ["unknown_model", "request", 0.003, 1],
  ];
  const last = Math.floor(now / minute) * minute;
  const loop = last - 26 * 60 * minute;
  const outage = last - 31 * 60 * minute;
  for (let time = last - 7 * 24 * 60 * minute; time <= last; time += minute) {
    const hour = new Date(time).getUTCHours();
    const busy = hour >= 7 && hour < 18 ? 1 : 0.15;
    for (const [code, side, chance, most] of kinds) {
      if (random() < chance * busy) refusals.push({ minute: time, code, side, count: some(most) });
    }
    if (time >= loop && time < loop + 40 * minute) {
      refusals.push({ minute: time, code: "budget_exhausted", side: "rule", count: 3 + some(6) });
    }
    if (time >= outage && time < outage + 3 * minute) {
      refusals.push({ minute: time, code: "state_unavailable", side: "gateway", count: 4 + some(8) });
    }
  }
  return refusals;
}

export function healthReport(
  events: UsageEvent[],
  breaks: Break[],
  refusals: MockRefusal[],
  from: string,
  to: string,
  stepSeconds: number,
): HealthReport {
  const length = stepSeconds * 1_000;
  const [first, last] = [Date.parse(from), Date.parse(to)];
  const buckets = new Map<string, HealthBucket & { waits: number[] }>();
  const bucketOf = (time: number, upstream: string) => {
    const start = Math.floor(time / length) * length;
    const id = `${start}|${upstream}`;
    let bucket = buckets.get(id);
    if (!bucket) {
      bucket = {
        start: new Date(start).toISOString(),
        upstream,
        requests: 0,
        failed: emptySides(),
        refused: emptySides(),
        attempts: 0,
        failedAttempts: {},
        rescued: 0,
        firstByteP50Millis: 0,
        firstByteP95Millis: 0,
        waits: [],
      };
      buckets.set(id, bucket);
    }
    return bucket;
  };
  const failovers = new Map<string, Failover>();

  for (const event of events) {
    const time = Date.parse(event.startedAt);
    if (time < first || time >= last) continue;
    const ended = bucketOf(time, event.upstream);
    ended.requests++;
    if (event.side) ended.failed[event.side]++;
    const tried = event.tried ?? [];
    for (const attempt of tried) {
      const bucket = bucketOf(time, attempt.upstream);
      bucket.attempts++;
      if (attempt.kind) {
        bucket.failedAttempts[attempt.kind] = (bucket.failedAttempts[attempt.kind] ?? 0) + 1;
        if (event.status < 400) bucket.rescued++;
      } else if (event.status < 400) bucket.waits.push(attempt.millis);
    }
    const failed = tried.filter((attempt) => attempt.kind);
    if (failed.length > 0 && tried.length > 1) {
      const target = event.status < 400 ? event.upstream : "";
      const kind = failed[0].kind as FailureKind;
      const id = [event.model, failed[0].upstream, target, kind].join("|");
      const failover = failovers.get(id) ?? {
        model: event.model,
        from: failed[0].upstream,
        to: target,
        kind,
        requests: 0,
        lostMillis: 0,
      };
      failover.requests++;
      failover.lostMillis += failed.reduce((sum, attempt) => sum + attempt.millis, 0);
      failovers.set(id, failover);
    }
  }

  // Refusals have no provider and no request, so they go into the bucket without an upstream.
  const byCode = new Map<string, Refusal>();
  for (const { minute: time, code, side, count } of refusals) {
    if (time < first || time >= last) continue;
    bucketOf(time, "").refused[side as keyof HealthBucket["refused"]] += count;
    const sum = byCode.get(code) ?? { code, side, count: 0 };
    sum.count += count;
    byCode.set(code, sum);
  }

  return {
    from,
    to,
    stepSeconds,
    refusals: [...byCode.values()].sort((left, right) => right.count - left.count),
    buckets: [...buckets.values()]
      .map(({ waits, ...bucket }) => {
        waits.sort((left, right) => left - right);
        return { ...bucket, firstByteP50Millis: percentile(waits, 0.5), firstByteP95Millis: percentile(waits, 0.95) };
      })
      .sort((left, right) => left.start.localeCompare(right.start) || left.upstream.localeCompare(right.upstream)),
    failovers: [...failovers.values()].sort((left, right) => right.requests - left.requests),
    breaks: breaks
      .filter((entry) => Date.parse(entry.openedAt) < last && Date.parse(entry.closedAt ?? to) >= first)
      .sort((left, right) => Date.parse(right.openedAt) - Date.parse(left.openedAt)),
  };
}
