// Why a request went where it went, and what it carried, invented from the
// request's own facts so that the same request always tells the same story.
import type {
  Decision,
  DecisionAttempt,
  DecisionCandidate,
  DecisionReason,
  StoredBody,
  StoredContent,
  UsageEvent,
} from "../src/lib/api/types.gen.ts";

/** A number from a text, the same on every run. */
export function hashOf(text: string): number {
  let hash = 2166136261;
  for (let index = 0; index < text.length; index++) hash = Math.imul(hash ^ text.charCodeAt(index), 16777619);
  return hash >>> 0;
}

const reason = (code: string, sentence: string): DecisionReason => ({ code, sentence });

/** The rule of the policy about models that routed a request. */
const routedBy = (rule: string) =>
  reason("route_rule", `The rule at ${rule} says where the model runs, and in which order.`);

/** The name a model has at a provider. */
const modelIdAt = (upstream: string, model: string) =>
  upstream.startsWith("bedrock") && model.startsWith("claude") ? `eu.anthropic.${model}-v1:0` : model;

const clock = (time: number) => new Date(time).toISOString().slice(11, 16);

const failed: Record<string, [number, string]> = {
  rate_limit: [429, "rate_limit"],
  server_error: [500, "server_error"],
  timeout: [0, "timeout"],
  auth: [401, "auth"],
  stream: [200, "stream"],
};

/** The provider a model goes to when its first one can't take it. */
function spareOf(event: UsageEvent): string | undefined {
  if (event.model.startsWith("claude-fable")) return undefined;
  if (event.model.startsWith("claude")) return event.upstream === "foundry-claude" ? undefined : "foundry-claude";
  return event.model === "gpt-6.1-sol" && event.upstream !== "foundry-gpt" ? "foundry-gpt" : undefined;
}

const formatOf = (event: UsageEvent): StoredBody["format"] =>
  event.endpoint.includes("responses") ? "responses" : event.endpoint.includes("chat") ? "chat" : "messages";

/** Whether the model's provider speaks another format than the program. */
const translated = (event: UsageEvent) => event.model.startsWith("claude") !== (formatOf(event) === "messages");

/**
 * Requests the gateway refused before they started. They have no usage event;
 * the ID is the one the program got back in `X-Aigw-Request-Id`.
 */
export const refusedRequests: Record<string, Decision> = {
  "019b76da-a800-79dd-84e4-61268c8034f5": {
    requestedModel: "opus",
    model: "claude-opus-5-5",
    renamed: reason("alias", 'The rule at models/main.sigil:18 (short_name) answers the name with "claude-opus-5-5".'),
    allowed: reason("grant_rule", 'The rule at access/main.sigil:16 (everyone) grants the models of "general".'),
    candidates: [],
    attempts: [],
    refused: reason("refused_budget", 'The budget "weekly" is used up: $150.00 of $150.00.'),
    status: 429,
    error: "budget_exceeded",
  },
  "019b76da-b1c4-7a02-9c11-3fd27e5a9b60": {
    requestedModel: "claude-fable-5-2",
    model: "claude-fable-5-2",
    allowed: reason(
      "grant_rule",
      'The rule at access/main.sigil:21 (engineering_builds_with_it) grants the models of "fable".',
    ),
    routed: routedBy("models/main.sigil:21 (must_not_be_stored)"),
    candidates: [
      {
        upstream: "bedrock-zdr",
        outcome: "skipped",
        reason: reason("breaker_open", "It is out after errors since 14:02:00 UTC."),
      },
      {
        upstream: "foundry-models",
        outcome: "skipped",
        reason: reason(
          "retention_unproven",
          'The request needs retention "none", and nothing proves it for this upstream right now.',
        ),
      },
    ],
    attempts: [],
    refused: reason("refused_no_upstream", "No upstream may serve this request, and each one says why."),
    status: 503,
    error: "no_upstream",
  },
};

export function decisionOf(event: UsageEvent): Decision {
  const hash = hashOf(event.requestId);
  const started = Date.parse(event.startedAt);
  const tried = event.tried?.length ? event.tried : [{ upstream: event.upstream, millis: event.firstByteMillis }];

  const attempts: DecisionAttempt[] = tried.map((attempt, index): DecisionAttempt => {
    const last = index === tried.length - 1;
    const id = `req_${hashOf(`${event.requestId}${index}`).toString(36)}`;
    const where = {
      modelId: modelIdAt(attempt.upstream, event.model),
      endpoint: attempt.upstream.startsWith("bedrock")
        ? event.model.startsWith("claude")
          ? "runtime"
          : "mantle"
        : undefined,
      format: event.model.startsWith("claude") ? "messages" : "responses",
    };
    if (!attempt.kind) {
      return {
        upstream: attempt.upstream,
        ...where,
        status: last ? event.status : 200,
        firstByteMillis: attempt.millis,
        durationMillis: last ? event.durationMillis : attempt.millis,
        providerRequestId: id,
      };
    }
    const [status, sentence] = failed[attempt.kind];
    const next = tried[index + 1];
    return {
      upstream: attempt.upstream,
      ...where,
      error: attempt.kind,
      status: attempt.status ?? status,
      durationMillis: attempt.millis,
      providerRequestId: attempt.kind === "timeout" ? undefined : id,
      next: next
        ? next.upstream === attempt.upstream
          ? reason("retry", `The same upstream was called again after this failure (${sentence}).`)
          : reason("moved", `The request moved to another upstream after this failure (${sentence}).`)
        : reason("stopped_nowhere", "No other upstream was left."),
    };
  });

  const names = [...new Set(tried.map(({ upstream }) => upstream))];
  const candidates: DecisionCandidate[] = names.map((upstream, index) => ({
    upstream,
    runsAs: modelIdAt(upstream, event.model),
    outcome: "called",
    reason:
      index === 0
        ? reason("first_in_order", "It is the first upstream in order.")
        : reason("next_in_order", "It is the first upstream in order that isn't out."),
  }));
  // Now and then a provider further up was ruled out before anything was sent.
  const ruledOut: Record<number, DecisionCandidate> = {
    0: {
      upstream: "bedrock-zdr",
      outcome: "skipped",
      reason: reason(
        "quota_full",
        "Its quota is at 384000 of 400000 tokens a minute, and with this request it would pass the mark of 95%.",
      ),
    },
    1: {
      upstream: "bedrock-zdr",
      outcome: "skipped",
      reason: reason("breaker_open", `It is out after errors since ${clock(started - 9 * 60_000)}:00 UTC.`),
    },
    2: {
      upstream: "foundry-models",
      outcome: "skipped",
      reason: reason(
        "retention_unproven",
        'The request needs retention "none", and nothing proves it for this upstream right now.',
      ),
    },
  };
  const skipped = event.model.startsWith("claude") ? ruledOut[hash % 23] : undefined;
  if (skipped && !names.includes(skipped.upstream)) {
    candidates.unshift(skipped);
    const first = candidates[1];
    first.reason = reason("next_in_order", "It is the first upstream in order that isn't out.");
  }
  const spare = spareOf(event);
  if (spare && !candidates.some(({ upstream }) => upstream === spare)) {
    candidates.push({ upstream: spare, outcome: "unused" });
  }

  const changes: DecisionReason[] = [];
  const format = formatOf(event);
  if (translated(event)) {
    const [from, to] =
      format === "messages" ? ["messages", "responses"] : [format === "chat" ? "chat" : "responses", "messages"];
    changes.push(reason("translated", `The request was translated from "${from}" to "${to}", and the answer back.`));
    if (format !== "messages") {
      changes.push(
        reason(
          "parameter_dropped",
          'The parameter "parallel_tool_calls" was left out, because the upstream rejects it.',
        ),
      );
    }
  }
  if (event.model.startsWith("claude") && hash % 5 === 0) {
    changes.push(reason("cache_points_added", "2 cache points were added."));
  }
  if (event.model.startsWith("claude") && event.upstream.startsWith("bedrock") && hash % 7 === 0) {
    changes.push(
      reason(
        "betas_moved",
        "These betas went into the body, where the upstream reads them: context-management-2025-06-27.",
      ),
    );
  }
  if (event.model.startsWith("gpt") && hash % 6 === 0) {
    changes.push(
      reason("web_search_intercepted", "Web searches the gateway ran itself, because the upstream has none: 1."),
    );
  }

  const renamed =
    event.requestedModel === event.model
      ? undefined
      : event.requestedModel === "auto"
        ? reason("auto_rule", `Rule 1 of the automatic model picked "${event.model}": the request has 812340 bytes.`)
        : reason("alias", `The rule at models/main.sigil:18 (short_name) answers the name with "${event.model}".`);

  const reserved = Math.max(event.costMicros * 3, 250_000);
  return {
    requestedModel: event.requestedModel,
    model: event.model,
    renamed,
    allowed: event.model.startsWith("claude-fable")
      ? reason(
          "grant_rule",
          'The rule at access/main.sigil:21 (engineering_builds_with_it) grants the models of "fable".',
        )
      : reason("grant_rule", 'The rule at access/main.sigil:16 (everyone) grants the models of "general".'),
    routed: routedBy(
      event.model.startsWith("claude-fable")
        ? "models/main.sigil:21 (must_not_be_stored)"
        : event.model.startsWith("claude")
          ? "models/main.sigil:22 (bedrock_first)"
          : event.model === "gpt-6.1-sol"
            ? "models/main.sigil:26 (fill_bedrock_quota)"
            : "models/main.sigil:28 (only_on_bedrock)",
    ),
    candidates,
    attempts,
    changes,
    // Fable runs under a rule of zero data retention.
    zeroRetention: event.retention === "none" ? true : undefined,
    // A secret found after the request began: the request keeps its event, and the decision says what stopped it.
    refused:
      event.error === "refused_403"
        ? reason("refused_secret", "The request held a secret, and the gateway is set to refuse those.")
        : undefined,
    budgets:
      event.status === 200
        ? [
            { name: "session", reservedMicros: reserved, settledMicros: event.costMicros },
            { name: "weekly", reservedMicros: reserved, settledMicros: event.costMicros },
          ]
        : [{ name: "weekly", reservedMicros: reserved, settledMicros: 0 }],
  };
}

const prompt = "The test for the retry helper fails on the second run. Find out why and fix it.";
const file = Array.from(
  { length: 40 },
  (_, line) =>
    `${String(line + 1).padStart(3)}  ${line % 9 === 0 ? "export " : "  "}function step${line}(input) { return retry(() => send(input), ${line}); }`,
).join("\n");
const closing =
  "The helper kept its counter between runs. I moved it into the call, and the test passes twice in a row.";

/** The request in the format the program used, as JSON text. */
function requestBody(format: StoredBody["format"], model: string): string {
  const tool = { name: "read_file", description: "Reads a file of the project.", input_schema: { type: "object" } };
  if (format === "messages") {
    return JSON.stringify({
      model,
      max_tokens: 8_192,
      stream: true,
      system: "You are a coding agent. Change only what the task needs.",
      tools: [tool, { ...tool, name: "run_tests", description: "Runs the tests." }],
      messages: [
        { role: "user", content: prompt },
        {
          role: "assistant",
          content: [
            { type: "text", text: "I'll read the helper first." },
            { type: "tool_use", id: "toolu_01", name: "read_file", input: { path: "src/retry.js" } },
          ],
        },
        { role: "user", content: [{ type: "tool_result", tool_use_id: "toolu_01", content: file }] },
      ],
    });
  }
  if (format === "responses") {
    return JSON.stringify({
      model,
      max_output_tokens: 8_192,
      stream: true,
      parallel_tool_calls: true,
      instructions: "You are a coding agent. Change only what the task needs.",
      tools: [
        { type: "function", name: "read_file" },
        { type: "function", name: "run_tests" },
      ],
      input: [
        { type: "message", role: "user", content: [{ type: "input_text", text: prompt }] },
        { type: "function_call", call_id: "call_01", name: "read_file", arguments: '{"path":"src/retry.js"}' },
        { type: "function_call_output", call_id: "call_01", output: file },
      ],
    });
  }
  return JSON.stringify({
    model,
    max_completion_tokens: 8_192,
    tools: [{ type: "function", function: { name: "read_file" } }],
    messages: [
      { role: "system", content: "You are a coding agent. Change only what the task needs." },
      { role: "user", content: prompt },
      {
        role: "assistant",
        content: null,
        tool_calls: [
          { id: "call_01", type: "function", function: { name: "read_file", arguments: '{"path":"src/retry.js"}' } },
        ],
      },
      { role: "tool", tool_call_id: "call_01", content: file },
    ],
  });
}

function answerBody(event: UsageEvent, format: StoredBody["format"]): string {
  if (format === "messages") {
    return JSON.stringify({
      type: "message",
      role: "assistant",
      model: event.model,
      stop_reason: "tool_use",
      content: [
        { type: "text", text: closing },
        { type: "tool_use", id: "toolu_02", name: "run_tests", input: { only: "retry" } },
      ],
    });
  }
  if (format === "responses") {
    return JSON.stringify({
      status: "completed",
      model: event.model,
      output: [
        { type: "message", role: "assistant", content: [{ type: "output_text", text: closing }] },
        { type: "function_call", call_id: "call_02", name: "run_tests", arguments: '{"only":"retry"}' },
      ],
    });
  }
  return JSON.stringify({
    model: event.model,
    choices: [
      {
        message: {
          role: "assistant",
          content: closing,
          tool_calls: [
            { id: "call_02", type: "function", function: { name: "run_tests", arguments: '{"only":"retry"}' } },
          ],
        },
      },
    ],
  });
}

/** Cuts the long texts of a body the way the gateway does: the body stays JSON, and each cut text ends in [CUT]. */
function cutTexts(body: string): string {
  return JSON.stringify(
    JSON.parse(body, (_, value) =>
      typeof value === "string" && value.length > 160 ? `${value.slice(0, 120)}[CUT]` : value,
    ),
  );
}

/**
 * What a request carried. `force` asks for a rare state: `cut` for a body
 * whose texts were cut, `broken` for one that was too long even without its
 * texts and ends in the middle.
 */
export function contentOf(event: UsageEvent, force?: string): StoredContent {
  const format = formatOf(event);
  const sent = requestBody(format, event.requestedModel);
  // About one request in seven was larger than what the gateway keeps of a body.
  const cut = force === "cut" || force === "broken" || hashOf(`${event.requestId}cut`) % 7 === 3;
  // Kept with every request, cut or not, and never a credential among them.
  const headers = {
    "Content-Type": ["application/json"],
    "User-Agent": [`${event.client ?? "unknown"}/${event.clientVersion ?? "1.0.0"}`],
    ...(format === "messages" ? { "Anthropic-Beta": ["context-management-2025-06-27"] } : {}),
  };
  const content: StoredContent = {
    sent: cut
      ? {
          format,
          body: force === "broken" ? sent.slice(0, Math.round(sent.length * 0.6)) : cutTexts(sent),
          truncated: true,
          bytes: 1_480_000,
          headers,
        }
      : { format, body: sent, bytes: sent.length, headers },
  };
  if (translated(event)) {
    const other = format === "messages" ? "responses" : "messages";
    const forwarded = requestBody(other, event.model);
    content.forwarded = { format: other, body: forwarded, bytes: forwarded.length };
  }
  if (event.status < 400) {
    const answer = answerBody(event, format);
    content.answer = { format, body: answer, bytes: answer.length };
  }
  return content;
}
