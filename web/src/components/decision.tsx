"use client";

import type { ReactNode } from "react";
import { CopyButton } from "@/components/copy";
import { Id } from "@/components/values";
import { useApi } from "@/lib/api/hooks";
import type {
  Decision,
  DecisionAttempt,
  DecisionCandidate,
  DecisionReason,
  RefusedRequest,
  UsageEvent,
} from "@/lib/api/types.gen";
import { chosenOf, decisionText, isPlain, resultOf } from "@/lib/decision";
import { duration, money } from "@/lib/format";
import { cn } from "@/lib/utils";

/**
 * A request the gateway refused before it started. It has no usage event and
 * is in no list; the program has its ID from `X-Aigw-Request-Id`. Shown where
 * a filter asks for exactly one request and the list has none.
 */
export function RefusedById({ id, otherwise }: { id: string; otherwise: ReactNode }) {
  const loaded = useApi<Decision>(`/api/v1/usage/events/${encodeURIComponent(id)}/decision`);
  if (loaded.loading) return <p className="text-muted-foreground">Asking the gateway.</p>;
  if (!loaded.data?.refused) return otherwise;
  return (
    <div className="max-w-5xl">
      <p className="text-xl font-bold">The gateway refused this request before it started</p>
      <p className="mt-1 mb-4 max-w-prose text-muted-foreground">
        That is why it is in no list: nothing ran and nothing was billed. This is what the gateway kept of it.
      </p>
      <Story decision={loaded.data} />
    </div>
  );
}

/**
 * What the gateway kept of one refused request, asked for when its row opens.
 * A gateway that kept no more than the line in the list says only the ID.
 */
export function WhyRefused({ item }: { item: RefusedRequest }) {
  const loaded = useApi<Decision>(`/api/v1/usage/events/${encodeURIComponent(item.requestId)}/decision`);
  return (
    <div className="space-y-3">
      <p className="flex flex-wrap items-baseline gap-x-2 text-sm">
        <span className="text-muted-foreground">The program got this ID in X-Aigw-Request-Id</span>
        <Id value={item.requestId} what="the request ID" />
      </p>
      {loaded.loading ? (
        <p className="text-muted-foreground">Asking the gateway.</p>
      ) : loaded.data?.refused ? (
        <Story decision={loaded.data} />
      ) : (
        <p className="text-muted-foreground">
          The gateway kept no more of it than this line
          {loaded.error && loaded.error.status !== 404 ? `: ${loaded.error.message}` : "."}
        </p>
      )}
    </div>
  );
}

/**
 * Why a request went where it went. It is asked for when the row opens. A
 * gateway that doesn't serve it answers 404, and then the section is left out.
 */
export function WhyHere({ event }: { event: UsageEvent }) {
  const loaded = useApi<Decision>(`/api/v1/usage/events/${encodeURIComponent(event.requestId)}/decision`);
  if (loaded.error) {
    return loaded.error.status === 404 ? null : (
      <Frame>
        <p className="text-muted-foreground">
          The gateway couldn't say why: {loaded.error.message}{" "}
          <button type="button" className="link" onClick={loaded.reload}>
            Try again
          </button>
        </p>
      </Frame>
    );
  }
  if (!loaded.data) {
    return (
      <Frame>
        <p className="text-muted-foreground">Asking the gateway.</p>
      </Frame>
    );
  }
  // An answer without the lists is no decision, whatever else it is.
  if (!Array.isArray(loaded.data.candidates) || !Array.isArray(loaded.data.attempts)) return null;
  return <Story decision={loaded.data} />;
}

function Frame({
  children,
  action,
  title = "Why it went here",
}: {
  children: ReactNode;
  action?: ReactNode;
  title?: string;
}) {
  return (
    <section className="border-t pt-3">
      <div className="flex items-center justify-between gap-3">
        <h4 className="font-bold">{title}</h4>
        {action}
      </div>
      <div className="mt-1">{children}</div>
    </section>
  );
}

export function Story({ decision }: { decision: Decision }) {
  // Codex asks the gateway itself to search the web. Such a request has no provider to choose.
  const searched = decision.changes?.find(({ code }) => code === "web_search_only");
  if (searched && !decision.refused) {
    return (
      <Frame>
        <p className="max-w-prose">
          <Because reason={searched} />
        </p>
      </Frame>
    );
  }
  // A request from before the gateway kept this has neither list. Saying "no provider was called" would be wrong.
  if (!decision.refused && decision.candidates.length === 0 && decision.attempts.length === 0) {
    return (
      <Frame>
        <p className="max-w-prose text-muted-foreground">
          The gateway kept no record of how it chose a provider for this request.
        </p>
      </Frame>
    );
  }
  const copy = (
    <CopyButton text={decisionText(decision)} what="the decision, with its codes">
      Copy as text
    </CopyButton>
  );
  if (isPlain(decision)) {
    const chosen = chosenOf(decision);
    const attempt = decision.attempts[0];
    return (
      <Frame action={copy}>
        <p className="max-w-prose text-pretty">
          {chosen ? (
            <>
              It went to <strong className="font-bold">{chosen.upstream}</strong>
              {chosen.first && `, the first provider of ${decision.model}`}, which answered on the first try
              {attempt?.firstByteMillis !== undefined && ` after ${duration(attempt.firstByteMillis)}`}. The gateway
              changed nothing about it.
            </>
          ) : (
            "No provider was called."
          )}
        </p>
        <details className="mt-1">
          <summary className="link w-fit cursor-pointer text-sm">Every step</summary>
          <Steps decision={decision} />
        </details>
      </Frame>
    );
  }
  return (
    <Frame action={copy} title={decision.refused && decision.attempts.length === 0 ? "Why it went nowhere" : undefined}>
      <Steps decision={decision} />
    </Frame>
  );
}

function Steps({ decision }: { decision: Decision }) {
  const { renamed, allowed, routed, candidates, attempts, changes, budgets } = decision;
  return (
    <dl className="mt-2 grid max-w-5xl gap-x-4 gap-y-3 sm:grid-cols-[7.5rem_minmax(0,1fr)]">
      {decision.refused && (
        <Step name="Refused">
          <strong className="font-bold text-critical">The gateway refused it.</strong>{" "}
          <Because reason={decision.refused} />
          {decision.status !== undefined && (
            <span className="text-muted-foreground">
              {" "}
              The program got status {decision.status}
              {decision.error && (
                <>
                  {" "}
                  with the error <code className="font-mono text-xs">{decision.error}</code>
                </>
              )}
              .
            </span>
          )}
        </Step>
      )}
      <Step name="Asked for">
        <code className="font-mono text-sm">{decision.requestedModel}</code>
        {renamed ? (
          <>
            . <Because reason={renamed} />
          </>
        ) : (
          ", which is the model's own name."
        )}
      </Step>
      {allowed && (
        <Step name="Allowed">
          <Because reason={allowed} />
        </Step>
      )}
      {routed && (
        <Step name="Routed">
          <Because reason={routed} />
        </Step>
      )}
      {decision.zeroRetention && (
        <Step name="Kept nowhere">
          A rule says that nobody may store this request. Only providers that are proven to keep nothing could take it,
          and the gateway stored nothing of it either.
        </Step>
      )}
      <Step name="Providers">
        {candidates.length ? (
          <ol className="space-y-1">
            {candidates.map((candidate, index) => (
              <CandidateLine key={candidate.upstream} candidate={candidate} number={index + 1} />
            ))}
          </ol>
        ) : (
          <span className="text-muted-foreground">
            {decision.refused
              ? "None was weighed. The gateway refused the request before that."
              : "The gateway didn't keep which providers it weighed when this request ran. The calls are below."}
          </span>
        )}
      </Step>
      <Step name={attempts.length === 1 ? "The call" : "The calls"}>
        {attempts.length === 0 ? (
          decision.refused ? (
            "None. No provider was called, so nothing was billed."
          ) : (
            "None. The request ended before a provider was called."
          )
        ) : (
          <ol className="space-y-2">
            {attempts.map((attempt, index) => (
              <AttemptLine
                // biome-ignore lint/suspicious/noArrayIndexKey: the same provider can be called twice, and the order is the story.
                key={index}
                attempt={attempt}
                number={index + 1}
                // The list of providers above already says what the model is called there.
                named={candidates.some(
                  ({ upstream, runsAs }) => upstream === attempt.upstream && runsAs === attempt.modelId,
                )}
              />
            ))}
          </ol>
        )}
      </Step>
      {/* A request that was refused before it started reached no provider, so there is nothing to compare. */}
      {(changes?.length || attempts.length > 0 || !decision.refused) && (
        <Step name="Changed">
          {changes?.length ? (
            <ul className="space-y-1">
              {changes.map((change) => (
                <li key={change.code}>
                  <Because reason={change} />
                </li>
              ))}
            </ul>
          ) : (
            <span className="text-muted-foreground">Nothing. The provider got the request as the program sent it.</span>
          )}
        </Step>
      )}
      {budgets?.length ? (
        <Step name="Budgets">
          <ul className="space-y-1">
            {budgets.map((charge) => (
              <li key={charge.name}>
                <strong className="font-bold">{charge.name}</strong>: held back {money(charge.reservedMicros)} at the
                start,{" "}
                {charge.settledMicros > 0
                  ? `charged ${money(charge.settledMicros)} at the end.`
                  : "and gave all of it back, because the request cost nothing."}
              </li>
            ))}
          </ul>
        </Step>
      ) : null}
    </dl>
  );
}

function Step({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div className="contents">
      <dt className="text-muted-foreground max-sm:-mb-2 max-sm:text-sm">{name}</dt>
      <dd className="min-w-0 text-pretty">{children}</dd>
    </div>
  );
}

/** The sentence of a reason, with its code in small print: support searches by the code. */
function Because({ reason }: { reason: DecisionReason }) {
  return (
    <span>
      {reason.sentence} <code className="font-mono text-xs whitespace-nowrap text-muted-foreground">{reason.code}</code>
    </span>
  );
}

const outcomes: Record<DecisionCandidate["outcome"], string> = {
  called: "Called.",
  skipped: "Skipped.",
  unused: "Not needed.",
};

function CandidateLine({ candidate, number }: { candidate: DecisionCandidate; number: number }) {
  const skipped = candidate.outcome === "skipped";
  return (
    <li
      className={cn(
        "grid grid-cols-[1.25rem_minmax(0,1fr)]",
        candidate.outcome === "unused" && "text-muted-foreground",
      )}
    >
      <span className="text-muted-foreground tabular-nums">{number}</span>
      <span>
        <strong className="font-bold">{candidate.upstream}</strong>
        {candidate.runsAs && (
          <>
            <span className="text-muted-foreground"> as </span>
            <code className="font-mono text-sm break-all">{candidate.runsAs}</code>
          </>
        )}{" "}
        <span className={cn(skipped && "font-semibold text-warning")}>{outcomes[candidate.outcome]}</span>{" "}
        {candidate.reason && <Because reason={candidate.reason} />}
      </span>
    </li>
  );
}

function AttemptLine({ attempt, number, named }: { attempt: DecisionAttempt; number: number; named: boolean }) {
  const modelId = named ? undefined : attempt.modelId;
  const { words, failed } = resultOf(attempt);
  return (
    <li className="grid grid-cols-[1.25rem_minmax(0,1fr)]">
      <span className="text-muted-foreground tabular-nums">{number}</span>
      <div className="min-w-0">
        <p className="flex flex-wrap items-baseline gap-x-4">
          <strong className="font-bold">{attempt.upstream}</strong>
          {(modelId || attempt.endpoint) && (
            <span>
              {modelId && (
                <>
                  <span className="text-muted-foreground">as </span>
                  <code className="font-mono text-sm break-all">{modelId}</code>
                </>
              )}
              {attempt.endpoint && (
                <span className="text-muted-foreground">
                  {modelId ? " on " : "on "}
                  {attempt.endpoint}
                </span>
              )}
            </span>
          )}
          <span className={cn(failed && "font-semibold text-warning")}>{words}</span>
          <span>
            <span className="text-muted-foreground">first words </span>
            {attempt.firstByteMillis === undefined ? "never" : `after ${duration(attempt.firstByteMillis)}`}
          </span>
          <span>
            <span className="text-muted-foreground">took </span>
            {duration(attempt.durationMillis)}
          </span>
          {attempt.providerRequestId && (
            <span className="inline-flex min-w-0 items-baseline gap-1">
              <span className="shrink-0 text-muted-foreground">provider's ID</span>
              <Id value={attempt.providerRequestId} what="the provider's ID" />
            </span>
          )}
        </p>
        {attempt.next && (
          <p>
            <Because reason={attempt.next} />
          </p>
        )}
      </div>
    </li>
  );
}
