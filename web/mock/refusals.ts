// The requests the mock gateway refused before they started. Written out by
// hand, so the list and each decision behind it are the same on every run.
import type { Decision, DecisionReason, RefusedRequest, User } from "../src/lib/api/types.gen.ts";
import { refusedRequests } from "./decision.ts";

const minute = 60_000;

const reasons: [status: number, error: string, reason: DecisionReason, model: string][] = [
  [
    429,
    "budget_exceeded",
    {
      code: "refused_budget",
      sentence: "The budget weekly is used up: $150.00 of $150.00. It starts again on Monday at 00:00.",
    },
    "opus",
  ],
  [
    403,
    "model_not_allowed",
    {
      code: "refused_model_access",
      sentence: 'No rule of the policy about access grants the person a model group with "claude-fable-5-2".',
    },
    "claude-fable-5-2",
  ],
  [
    429,
    "too_many_requests",
    { code: "refused_concurrency", sentence: "The person had 20 requests running, which is the most at once." },
    "gpt-6.2-sol",
  ],
  [
    403,
    "account_blocked",
    {
      code: "refused_blocked",
      sentence: "An administrator blocked the account: Laptop reported lost. Waiting for IT.",
    },
    "claude-sonnet-5-5",
  ],
  [
    503,
    "no_upstream",
    { code: "refused_no_upstream", sentence: "No provider may serve this request." },
    "claude-fable-5-2",
  ],
];

/** Who was refused, how long ago in minutes, why, and how many followed in the same minute. */
const script: [user: number, ago: number, why: number, more?: number][] = [
  [0, 14, 0],
  [3, 55, 2, 31],
  [3, 56, 2],
  [0, 190, 4],
  [11, 600, 3],
  [11, 602, 3],
  [5, 1500, 1],
  [7, 2200, 0],
  [7, 2201, 0],
  [2, 3900, 1],
  [8, 5100, 2, 4],
  [0, 6100, 1],
];

const known = Object.keys(refusedRequests);

export function refusalsOf(users: User[], now: number): RefusedRequest[] {
  return script.map(([user, ago, why, more], index): RefusedRequest => {
    const [status, error, reason, requestedModel] = reasons[why];
    const who = users[user];
    // The two refusals of the signed-in person with a whole decision behind them keep their known IDs.
    const requestId =
      index === 0
        ? known[0]
        : index === 3
          ? known[1]
          : `019b76da-c${String(index).padStart(3, "0")}-7000-8000-${String(index).padStart(12, "0")}`;
    return {
      requestId,
      at: new Date(now - ago * minute).toISOString(),
      user: who.id,
      userName: who.name,
      endpoint: requestedModel.startsWith("gpt") ? "/v1/responses" : "/v1/messages",
      requestedModel,
      model: requestedModel === "opus" ? "claude-opus-5-5" : requestedModel,
      status,
      error,
      reason,
      more,
    };
  });
}

/** What the gateway kept of one of them. */
export function refusedDecision(item: RefusedRequest): Decision {
  return (
    refusedRequests[item.requestId] ?? {
      requestedModel: item.requestedModel ?? "",
      model: item.model ?? "",
      candidates: [],
      attempts: [],
      refused: item.reason,
      status: item.status,
      error: item.error,
    }
  );
}
